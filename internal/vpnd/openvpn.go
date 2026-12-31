package vpnd

import (
	"context"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
)

// OpenVPN runs the OpenVPN servers: the first one (waited for on fresh
// installs) and every one added in trapdoor (<dir>/<id>/server.conf with a
// trapdoor.json next to it). When one exits (trapdoor restarts it with SIGTERM
// through the management interface, or it crashes) it is started again here, so
// that the agent, which shares the container's network, keeps working. A
// trapdoor.stopped next to server.conf ends it.
//
// What runs is kept in a state directory, a file per server: a new process
// takes over the OpenVPNs of the one before, and nobody is disconnected.
type OpenVPN struct {
	dirs   Dirs
	sys    Daemons
	say    func(format string, args ...any)
	state  string
	nat    NAT
	rules  *Rules
	exited map[string]<-chan int // of those this process started
	waited bool                  // said that the first one has no server.conf yet
}

// NewOpenVPN returns an OpenVPN that keeps its state in the directory state,
// and starts a server when rules has its access rules in place.
func NewOpenVPN(dirs Dirs, sys Daemons, say func(format string, args ...any), state string, nat NAT, rules *Rules) *OpenVPN {
	return &OpenVPN{dirs: dirs, sys: sys, say: say, state: state, nat: nat, rules: rules, exited: map[string]<-chan int{}}
}

const firstID = "openvpn"

// ovAgain: a server that failed is started again after this long; ovEnd: at
// the container's stop it is killed when it has not ended after this long.
var ovAgain, ovEnd = 5 * time.Second, 20 * time.Second

// ovRun is what is known of one server.
type ovRun struct {
	Conf      string    `json:"conf"`
	PID       int       `json:"pid"` // 0 = it does not run
	At        time.Time `json:"at"`  // when it was started
	Again     time.Time `json:"again"`
	NATSource string    `json:"nat_source"`
	NATIface  string    `json:"nat_iface"`
}

// Sync starts and stops what has to be.
func (o *OpenVPN) Sync(ctx context.Context) {
	first := filepath.Join(o.dirs.OpenVPN, "server.conf")
	if !exists(first) && !o.waited {
		o.waited = true
		o.say("openvpn: waiting for %s", first)
	}
	confs := map[string]string{firstID: first}
	added, _ := filepath.Glob(filepath.Join(o.dirs.Servers, "*", "server.conf")) // only a bad pattern is an error
	for _, conf := range added {
		dir := filepath.Dir(conf)
		if id := filepath.Base(dir); id != firstID && exists(filepath.Join(dir, "trapdoor.json")) { // only servers trapdoor manages
			confs[id] = conf
		}
	}
	for _, id := range o.known() { // also the ones that are gone
		if confs[id] == "" {
			confs[id] = o.read(id).Conf
		}
	}
	o.server(ctx, firstID, first)
	delete(confs, firstID)
	for _, id := range slices.Sorted(maps.Keys(confs)) {
		if ctx.Err() != nil {
			return
		}
		o.server(ctx, id, confs[id])
	}
}

func (o *OpenVPN) server(ctx context.Context, id, conf string) {
	st, known := o.read(id), exists(o.path(id))
	stop := exists(filepath.Join(filepath.Dir(conf), "trapdoor.stopped"))
	if st.PID != 0 {
		if o.sys.Running(st.PID, conf) {
			if stop { // the agent asks it to end; here too, for when it could not
				o.sys.Signal(st.PID, syscall.SIGTERM)
			}
			return
		}
		code, sure := o.code(id)
		st.PID = 0
		if !stop && exists(conf) {
			switch {
			case sure && code != 0:
				st.Again = time.Now().Add(ovAgain)
				o.say("%s: exited with %d, starting again in %.0fs", id, code, ovAgain.Seconds())
			case sure:
				o.say("%s: exited, starting again (restart requested)", id)
			default:
				st.Again = st.At.Add(ovAgain) // not over and over
				o.say("%s: exited, starting again", id)
			}
		}
		o.write(id, st)
	}
	if gone := !exists(conf); stop || gone {
		if known {
			o.unnat(ctx, &st)
			if ctx.Err() != nil {
				return
			}
			_ = os.Remove(o.path(id))
			if gone {
				o.say("%s: removed, stopped", id)
			} else {
				o.say("%s: stopped", id)
			}
		}
		return
	}
	if time.Now().Before(st.Again) {
		return
	}
	if !known {
		dir := filepath.Dir(conf)
		chain := "TD-" + id
		if id == firstID {
			chain = firstChain
		}
		o.rules.wait(ctx, filepath.Join(dir, "trapdoor-firewall.rules"), chain)
		if ctx.Err() != nil || !exists(conf) {
			return
		}
		if id != firstID {
			o.say("%s: starting OpenVPN", id)
		}
	}
	st.Conf = conf
	o.masquerade(ctx, id, &st)
	if ctx.Err() != nil {
		o.write(id, st) // Stop takes the NAT rule out
		return
	}
	pid, exited, err := o.sys.Start(filepath.Dir(conf), nil, "openvpn", "--config", conf)
	st.At = time.Now()
	if err != nil {
		st.Again = st.At.Add(ovAgain)
		o.say("%s: %v, trying again in %.0fs", id, err, ovAgain.Seconds())
	} else {
		st.PID, st.Again, o.exited[id] = pid, time.Time{}, exited
	}
	o.write(id, st)
}

// code is a server's exit code; not sure: another process started it.
func (o *OpenVPN) code(id string) (code int, sure bool) {
	c := o.exited[id]
	delete(o.exited, id)
	if c == nil {
		return 0, false
	}
	select {
	case code = <-c:
		return code, true
	case <-time.After(time.Second):
		return 0, false
	}
}

// masquerade lets the server's clients out. The rule follows the VPN subnet,
// which is read again before every start.
func (o *OpenVPN) masquerade(ctx context.Context, id string, st *ovRun) {
	source := o.nat.Subnet
	if source != "" && id != firstID {
		source = "auto" // a subnet is for the first server
	}
	if source == "auto" {
		b, _ := os.ReadFile(st.Conf)
		source = serverSubnet(b)
	}
	iface := o.nat.Iface
	if iface == "" && source != "" {
		iface = defaultIface(ctx, o.sys)
	}
	if source == st.NATSource && iface == st.NATIface {
		return
	}
	o.unnat(ctx, st)
	if source == "" || ctx.Err() != nil {
		return
	}
	if iface == "" {
		o.say("%s: NAT setup failed: no default route; set VPN_NAT_IFACE", id)
		return
	}
	if _, err := o.sys.Run(ctx, "iptables", natRule("-C", source, iface)...); err != nil {
		if out, err := o.sys.Run(ctx, "iptables", natRule("-A", source, iface)...); err != nil {
			o.say("%s: NAT setup failed: %s", id, lastLines(out, 1))
			return
		}
	}
	st.NATSource, st.NATIface = source, iface
	o.say("%s: NAT %s via %s", id, source, iface)
}

func (o *OpenVPN) unnat(ctx context.Context, st *ovRun) {
	if st.NATSource != "" {
		_, _ = o.sys.Run(ctx, "iptables", natRule("-D", st.NATSource, st.NATIface)...) // an error: it is gone already
	}
	st.NATSource, st.NATIface = "", ""
}

// serverSubnet reads "server <network> <mask>" from a server.conf.
func serverSubnet(conf []byte) string {
	for line := range strings.Lines(string(conf)) {
		if f := strings.Fields(line); len(f) >= 3 && f[0] == "server" {
			return f[1] + "/" + f[2]
		}
	}
	return ""
}

// Stop ends every server and waits until they have.
func (o *OpenVPN) Stop(ctx context.Context) {
	ids := o.known()
	for _, id := range ids {
		if st := o.read(id); st.PID != 0 && o.sys.Running(st.PID, st.Conf) {
			o.sys.Signal(st.PID, syscall.SIGTERM)
		}
	}
	end := time.Now().Add(ovEnd)
	for _, id := range ids {
		st := o.read(id)
		for st.PID != 0 && o.sys.Running(st.PID, st.Conf) {
			if time.Now().After(end) {
				o.sys.Signal(st.PID, syscall.SIGKILL)
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		o.unnat(ctx, &st)
		_ = os.Remove(o.path(id))
	}
}

func (o *OpenVPN) path(id string) string { return filepath.Join(o.state, id+".json") }

// known are the servers there is state of.
func (o *OpenVPN) known() []string {
	files, _ := filepath.Glob(filepath.Join(o.state, "*.json"))
	var out []string
	for _, f := range files {
		out = append(out, strings.TrimSuffix(filepath.Base(f), ".json"))
	}
	return out
}

func (o *OpenVPN) read(id string) ovRun {
	var st ovRun
	if b, err := os.ReadFile(o.path(id)); err == nil {
		_ = json.Unmarshal(b, &st) // unreadable: as if new
	}
	return st
}

func (o *OpenVPN) write(id string, st ovRun) {
	if err := saveState(o.path(id), st); err != nil {
		o.say("%s: %v", id, err)
	}
}
