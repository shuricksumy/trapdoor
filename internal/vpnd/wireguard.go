package vpnd

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/shuricksumy/trapdoor/internal/firewall"
)

// NAT is how VPN clients get out: Iface is VPN_NAT_IFACE ("" = the default
// route's); Off when VPN_NAT_SUBNET is set empty.
type NAT struct {
	Iface string
	Off   bool
}

// WireGuard runs the WireGuard or the AmneziaWG servers (TD_WIREGUARD=file, see
// wgFile in internal/agent/wgrun.go): each interface the agent describes with
// <id>.json and <id>.conf is brought up, changes are applied with
// `wg syncconf` (nobody is disconnected), its subnet gets NAT unless there is
// an <id>.nonat, and an <id>.stopped takes it down. Answered in <id>.dump
// (`wg show <id> dump` without keys, every second) and <id>.error.
//
// What is up is kept in a state directory, a file per interface: a new process
// goes on without touching it.
type WireGuard struct {
	kind       string // in the log
	dir        string
	tool       string // wg or awg
	quick      string // wg-quick or awg-quick
	sys        System
	say        func(format string, args ...any)
	state      string
	nat        NAT
	rules      *Rules
	noNATIface bool // said that there is none
}

// NewWireGuard returns the part for the WireGuard servers. It keeps its state
// in a directory in state, and starts a server when rules has its access rules
// in place.
func NewWireGuard(dirs Dirs, sys System, say func(format string, args ...any), state string, nat NAT, rules *Rules) *WireGuard {
	return &WireGuard{kind: "wireguard", dir: dirs.WireGuard, tool: "wg", quick: "wg-quick",
		sys: sys, say: say, state: filepath.Join(state, "wg"), nat: nat, rules: rules}
}

// NewAmneziaWG is NewWireGuard for the AmneziaWG servers.
func NewAmneziaWG(dirs Dirs, sys System, say func(format string, args ...any), state string, nat NAT, rules *Rules) *WireGuard {
	return &WireGuard{kind: "amneziawg", dir: dirs.AmneziaWG, tool: "awg", quick: "awg-quick",
		sys: sys, say: say, state: filepath.Join(state, "awg"), nat: nat, rules: rules}
}

// wgUp is what is known of one interface.
type wgUp struct {
	Sum      string         `json:"sum"`    // checksum of the configuration in effect; "" = down
	Failed   string         `json:"failed"` // the one that did not work: not tried again
	Address  string         `json:"address"`
	Routes   []netip.Prefix `json:"routes"`    // networks behind the clients
	NATIface string         `json:"nat_iface"` // where Address has NAT to
	NATSaid  string         `json:"nat_said"`  // on or off, in the log
}

// Sync brings every interface up to date.
func (w *WireGuard) Sync(ctx context.Context) {
	if !w.sys.Has(w.tool) {
		return
	}
	confs, _ := filepath.Glob(filepath.Join(w.dir, "*.conf")) // only a bad pattern is an error
	for _, conf := range confs {
		if ctx.Err() != nil {
			return
		}
		id := strings.TrimSuffix(filepath.Base(conf), ".conf")
		if !exists(w.file(id, ".json")) {
			continue // only interfaces trapdoor manages
		}
		if exists(w.file(id, ".stopped")) {
			w.stopped(ctx, id, conf)
			continue
		}
		w.server(ctx, id, conf)
	}
	for _, id := range w.known() {
		if ctx.Err() != nil {
			return
		}
		if _, err := os.Stat(w.file(id, ".conf")); errors.Is(err, fs.ErrNotExist) {
			w.down(ctx, id, "")
			if ctx.Err() != nil {
				return
			}
			w.unreport(id)
			_ = os.Remove(w.file(id, ".fwstatus"))
			_ = os.Remove(w.path(id))
			w.say("%s %s: removed", w.kind, id)
		}
	}
}

func (w *WireGuard) server(ctx context.Context, id, conf string) {
	b, err := os.ReadFile(conf)
	if err != nil {
		return // removed just now
	}
	sum := firewall.Hash(string(b))
	st := w.read(id)
	if st.Failed == sum {
		return // tried again when it changes
	}
	address, routes := parseWG(b)
	fail := func(out string, err error) {
		if ctx.Err() != nil {
			return // cut short, says nothing
		}
		if out = lastLines(out, 1); out == "" {
			out = err.Error()
		}
		st.Failed = sum
		w.write(id, st)
		writeFile(w.file(id, ".error"), out+"\n")
		w.say("%s %s: %s", w.kind, id, out)
	}

	_, there := device(w.sys.Devices(), id)
	switch {
	case there && st.Sum == sum:
	case there && st.Sum != "" && st.Address == address:
		if out, err := w.syncconf(ctx, id, conf); err != nil {
			fail(out, err)
			return
		}
		w.route(ctx, id, st.Routes, routes)
		w.say("%s %s: peers updated", w.kind, id)
	default:
		what := "up"
		if there { // another address, or not ours: left by a container that was killed
			what = "restarted"
			w.down(ctx, id, conf)
			st = w.read(id)
		} else {
			w.unnat(ctx, &st) // it went away by itself; its address may be another one now
		}
		w.rules.wait(ctx, w.file(id, ".rules"), "TD-"+id)
		if ctx.Err() != nil {
			return
		}
		// First: it says what to take down again.
		st.Address = address
		w.write(id, st)
		if out, err := w.sys.Run(ctx, w.quick, "up", conf); err != nil {
			fail(out, err)
			return
		}
		w.say("%s %s: %s (%s)", w.kind, id, what, address)
	}
	if ctx.Err() != nil {
		return // Stop takes it down
	}
	if st.Sum != sum || st.Failed != "" {
		st.Sum, st.Address, st.Routes, st.Failed = sum, address, routes, ""
		w.write(id, st)
	}
	_ = os.Remove(w.file(id, ".error"))
	w.masquerade(ctx, id, &st)
	w.report(ctx, id)
}

// syncconf applies the configuration to the running interface.
func (w *WireGuard) syncconf(ctx context.Context, id, conf string) (string, error) {
	out, err := w.sys.Run(ctx, w.quick, "strip", conf)
	if err != nil {
		return out, err
	}
	file := filepath.Join(w.state, id+".strip") // it has the private key
	defer func() { _ = os.Remove(file) }()
	if err := os.WriteFile(file, []byte(out+"\n"), 0o600); err != nil {
		return "", err
	}
	return w.sys.Run(ctx, w.tool, "syncconf", id, file)
}

// route follows the networks behind the clients: syncconf does not, only
// wg-quick up does. The routes it does not know of are left alone.
func (w *WireGuard) route(ctx context.Context, id string, old, now []netip.Prefix) {
	for _, p := range old {
		if !slices.Contains(now, p) {
			_, _ = w.sys.Run(ctx, "ip", "route", "del", p.String(), "dev", id) // an error: it is gone already
		}
	}
	for _, p := range now {
		if slices.Contains(old, p) {
			continue
		}
		// Not "replace": it could take away the way to a network of the server's own.
		if out, err := w.sys.Run(ctx, "ip", "route", "add", p.String(), "dev", id); err != nil && ctx.Err() == nil {
			w.say("%s %s: no route to %s: %s", w.kind, id, p, lastLines(out, 1))
		}
	}
}

// parseWG reads a configuration's address line and the networks behind the
// clients: what wg-quick adds routes for.
func parseWG(conf []byte) (address string, routes []netip.Prefix) {
	var own []netip.Prefix
	for line := range strings.Lines(string(conf)) {
		k, v, _ := strings.Cut(line, "=")
		v = strings.TrimSpace(v)
		switch strings.TrimSpace(k) {
		case "Address":
			if address == "" {
				address = v
			}
			for s := range strings.SplitSeq(v, ",") {
				if p, err := netip.ParsePrefix(strings.TrimSpace(s)); err == nil {
					own = append(own, p)
				}
			}
		case "AllowedIPs":
			for s := range strings.SplitSeq(v, ",") {
				p, err := netip.ParsePrefix(strings.TrimSpace(s))
				inside := func(o netip.Prefix) bool { return o.Contains(p.Addr()) && p.Bits() >= o.Bits() }
				if err != nil || p.Bits() == 0 || slices.ContainsFunc(own, inside) {
					continue
				}
				if p = p.Masked(); !slices.Contains(routes, p) {
					routes = append(routes, p)
				}
			}
		}
	}
	return address, routes
}

// masquerade adds the NAT rule, or takes it out when it is off for this server
// (a router has a route to its subnet).
func (w *WireGuard) masquerade(ctx context.Context, id string, st *wgUp) {
	before := *st
	said := "off"
	if w.nat.Off || exists(w.file(id, ".nonat")) {
		if st.NATIface == "" && st.NATSaid != said { // left by a container that was killed
			st.NATIface = w.natIface(ctx)
		}
		w.unnat(ctx, st)
	} else if st.Address != "" {
		said = "on"
		iface := w.natIface(ctx)
		if iface == "" {
			if !w.noNATIface {
				w.noNATIface = true
				w.say("vpn: no default route to NAT WireGuard / AmneziaWG clients through; set VPN_NAT_IFACE")
			}
			return
		}
		if st.NATIface != iface {
			w.unnat(ctx, st)
			st.NATIface = iface
		}
		if _, err := w.sys.Run(ctx, "iptables", natRule("-C", st.Address, iface)...); err != nil {
			if out, err := w.sys.Run(ctx, "iptables", natRule("-A", st.Address, iface)...); err != nil {
				if ctx.Err() == nil {
					w.say("%s %s: NAT setup failed: %s", w.kind, id, lastLines(out, 1))
				}
				return
			}
		}
	}
	if st.NATSaid != said {
		st.NATSaid = said
		w.say("%s %s: NAT %s", w.kind, id, said)
	}
	if st.NATIface != before.NATIface || st.NATSaid != before.NATSaid {
		w.write(id, *st)
	}
}

func (w *WireGuard) natIface(ctx context.Context) string {
	if w.nat.Iface != "" {
		return w.nat.Iface
	}
	return defaultIface(ctx, w.sys)
}

// unnat takes the NAT rule out.
func (w *WireGuard) unnat(ctx context.Context, st *wgUp) {
	if st.NATIface != "" && st.Address != "" {
		_, _ = w.sys.Run(ctx, "iptables", natRule("-D", st.Address, st.NATIface)...) // an error: it is gone already
	}
	st.NATIface = ""
}

// natRule is for the first address: the agent gives a server one, an IPv4 one.
func natRule(op, address, iface string) []string {
	source, _, _ := strings.Cut(address, ",")
	return []string{"-t", "nat", op, "POSTROUTING", "-s", source, "-o", iface, "-j", "MASQUERADE"}
}

// down takes an interface down. conf is its configuration, "" when that is gone.
func (w *WireGuard) down(ctx context.Context, id, conf string) {
	st := w.read(id)
	if _, there := device(w.sys.Devices(), id); there {
		err := errors.New("no configuration")
		if conf != "" {
			_, err = w.sys.Run(ctx, w.quick, "down", conf)
		}
		if err != nil {
			_, _ = w.sys.Run(ctx, "ip", "link", "del", id)
		}
	}
	w.unnat(ctx, &st)
	if ctx.Err() != nil {
		return // cut short by the container's stop, which does it again
	}
	w.write(id, wgUp{NATSaid: st.NATSaid})
}

// stopped: stopped in trapdoor, so down and nothing reported.
func (w *WireGuard) stopped(ctx context.Context, id, conf string) {
	_, there := device(w.sys.Devices(), id)
	if st := w.read(id); there || st.Sum != "" || st.Failed != "" {
		w.down(ctx, id, conf)
		if ctx.Err() != nil {
			return
		}
	}
	if there {
		w.say("%s %s: stopped", w.kind, id)
	}
	w.unreport(id)
}

// report writes the dump. Keys stay out of it: the private key (first column
// of the interface's line) and the preshared keys (second of the clients').
func (w *WireGuard) report(ctx context.Context, id string) {
	out, err := w.sys.Run(ctx, w.tool, "show", id, "dump")
	if err != nil || out == "" {
		return // the agent notices that it gets old
	}
	lines := strings.Split(out, "\n")
	for i, l := range lines {
		f := strings.Split(l, "\t")
		if hide := min(i, 1); len(f) > hide {
			f[hide] = "(hidden)"
		}
		lines[i] = strings.Join(f, "\t")
	}
	writeFile(w.file(id, ".dump"), strings.Join(lines, "\n")+"\n")
}

func (w *WireGuard) unreport(id string) {
	_ = os.Remove(w.file(id, ".dump"))
	_ = os.Remove(w.file(id, ".error"))
}

// Stop takes the interfaces down: on the host's network they would outlive the
// container.
func (w *WireGuard) Stop(ctx context.Context) {
	for _, id := range w.known() {
		if _, there := device(w.sys.Devices(), id); there {
			// Not wg-quick: it would run for a while, and the container's time is short.
			_, _ = w.sys.Run(ctx, "ip", "link", "del", id)
			w.say("%s: down (container stopping)", id)
		}
		st := w.read(id)
		w.unnat(ctx, &st)
		_ = os.Remove(w.path(id))
	}
}

func (w *WireGuard) file(id, ext string) string { return filepath.Join(w.dir, id+ext) }
func (w *WireGuard) path(id string) string      { return filepath.Join(w.state, id+".json") }

// known are the interfaces there is state of.
func (w *WireGuard) known() []string {
	files, _ := filepath.Glob(filepath.Join(w.state, "*.json"))
	var out []string
	for _, f := range files {
		out = append(out, strings.TrimSuffix(filepath.Base(f), ".json"))
	}
	return out
}

func (w *WireGuard) read(id string) wgUp {
	var st wgUp
	if b, err := os.ReadFile(w.path(id)); err == nil {
		_ = json.Unmarshal(b, &st) // unreadable: as if new
	}
	return st
}

func (w *WireGuard) write(id string, st wgUp) {
	b, err := json.Marshal(st)
	if err == nil {
		err = os.MkdirAll(w.state, 0o700)
	}
	if err == nil {
		err = os.WriteFile(w.path(id)+".tmp", b, 0o600)
	}
	if err == nil {
		err = os.Rename(w.path(id)+".tmp", w.path(id))
	}
	if err != nil {
		w.say("%s %s: %v", w.kind, id, err)
	}
}

// Alive is the sign of life for the agent (internal/agent/vpnalive.go): while
// changes are applied, a file's time is renewed every 10 seconds. When that
// stops the web UI says so.
type Alive struct {
	path string
	last time.Time
}

// NewAlive returns an Alive for the file next to the first server's.
func NewAlive(dirs Dirs) *Alive {
	return &Alive{path: filepath.Join(dirs.OpenVPN, "trapdoor-vpn.alive")}
}

// Sync implements Part.
func (a *Alive) Sync(context.Context) {
	now := time.Now()
	if d := now.Sub(a.last); d >= 0 && d < 10*time.Second {
		return
	}
	a.last = now
	if err := os.Chtimes(a.path, now, now); err != nil {
		_ = os.WriteFile(a.path, nil, 0o644) //nolint:gosec // empty; the agent may run as another user
	}
}

// Stop implements Part: the agent sees it getting old.
func (a *Alive) Stop(context.Context) {}
