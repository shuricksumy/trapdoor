package vpnd

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/shuricksumy/trapdoor/internal/firewall"
)

// Rules applies each server's access rules (TD_FIREWALL=file, see
// internal/agent/fwtarget.go): an iptables-restore file with one chain, jumped
// to from INPUT and FORWARD for the server's device. Answered in the status
// file: "ok <sum>" or "error <sum> <message>".
//
// They do not wait for the device: a server is started
// when its rules are in place (wait; docker/vpn-entrypoint.sh reads "sum" in the
// state directory for OpenVPN). They
// stay when this process ends, and while the device of a removed server is
// still there: a client must never get past them.
type Rules struct {
	dirs  Dirs
	sys   System
	say   func(format string, args ...any)
	state string
}

// NewRules returns a Rules that keeps its state in the directory state.
func NewRules(dirs Dirs, sys System, say func(format string, args ...any), state string) *Rules {
	return &Rules{dirs: dirs, sys: sys, say: say, state: state}
}

// The first OpenVPN server's chain and devices. The others have the chain
// TD-<id> and the device <id>.
const (
	firstChain = "TD-FWD"
	firstIface = "tun+"
)

type ruleSet struct {
	name          string // in the log
	chain, iface  string
	rules, status string // the agent's file and the answer
	marker        string // there as long as the server is
}

// sets are the servers with access rules.
func (r *Rules) sets() []ruleSet {
	const rules, status = "trapdoor-firewall.rules", "trapdoor-firewall.status"
	var out []ruleSet
	if path := filepath.Join(r.dirs.OpenVPN, rules); exists(path) {
		out = append(out, ruleSet{"openvpn", firstChain, firstIface, path, filepath.Join(r.dirs.OpenVPN, status), ""})
	}
	added, _ := filepath.Glob(filepath.Join(r.dirs.Servers, "*", rules)) // only a bad pattern is an error
	for _, path := range added {
		dir := filepath.Dir(path)
		id := filepath.Base(dir)
		if marker := filepath.Join(dir, "trapdoor.json"); id != "openvpn" && exists(marker) {
			out = append(out, ruleSet{id, "TD-" + id, id, path, filepath.Join(dir, status), marker})
		}
	}
	for _, wg := range []struct{ dir, label string }{{r.dirs.WireGuard, "wireguard "}, {r.dirs.AmneziaWG, "amneziawg "}} {
		found, _ := filepath.Glob(filepath.Join(wg.dir, "*.rules"))
		for _, path := range found {
			base := strings.TrimSuffix(path, ".rules")
			id := filepath.Base(base)
			if exists(base + ".json") {
				out = append(out, ruleSet{wg.label + id, "TD-" + id, id, path, base + ".fwstatus", base + ".json"})
			}
		}
	}
	return out
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// Files of a chain's state.
const (
	ruSum    = "sum"    // of the rules in effect, or that could not be applied
	ruRules  = "rules"  // what iptables-restore reads
	ruIface  = "iface"  // to take the chain out again
	ruMarker = "marker" // empty for the first server, which is never removed
	ruStatus = "status" // the answer, removed with the server
)

// Sync brings every server's access rules up to date.
func (r *Rules) Sync(ctx context.Context) {
	for _, s := range r.sets() {
		if ctx.Err() != nil {
			return
		}
		r.server(ctx, s)
	}
	for _, chain := range r.known() {
		marker := r.read(chain, ruMarker)
		if marker == "" {
			continue
		}
		if _, err := os.Stat(marker); !errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if _, up := device(r.sys.Devices(), r.read(chain, ruIface)); !up {
			_ = os.Remove(r.read(chain, ruStatus)) // written while the agent removed the rest
			r.remove(ctx, chain)
		}
	}
}

func (r *Rules) server(ctx context.Context, s ruleSet) {
	b, err := os.ReadFile(s.rules)
	if err != nil {
		return // removed just now
	}
	sum := firewall.Hash(string(b))
	if r.read(s.chain, ruSum) == sum {
		return
	}
	out, err := r.apply(ctx, s, b)
	if err != nil {
		if ctx.Err() != nil {
			return // cut short, says nothing about the rules
		}
		if out == "" {
			out = err.Error()
		}
		out = strings.Join(strings.Fields(out), " ")
		answer(s.status, "error "+sum+" "+out)
		r.say("%s: access rules failed: %s", s.name, out)
	} else {
		answer(s.status, "ok "+sum)
		r.say("%s: access rules applied", s.name)
	}
	// Last, and also after an error: not tried again before the rules change.
	if err := os.WriteFile(filepath.Join(r.state, s.chain, ruSum), []byte(sum), 0o600); err != nil {
		r.say("%s: %v", s.name, err)
	}
}

func (r *Rules) apply(ctx context.Context, s ruleSet, rules []byte) (string, error) {
	dir := filepath.Join(r.state, s.chain)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	for n, v := range map[string]string{ruIface: s.iface, ruMarker: s.marker, ruStatus: s.status, ruRules: string(rules)} {
		if err := os.WriteFile(filepath.Join(dir, n), []byte(v), 0o600); err != nil {
			return "", err
		}
	}
	// One transaction: the old rules hold until the new ones do.
	if out, err := r.sys.Run(ctx, "iptables-restore", "--noflush", filepath.Join(dir, ruRules)); err != nil {
		return out, err
	}
	for _, c := range []string{"INPUT", "FORWARD"} {
		if out, err := addJump(ctx, r.sys, jump{"", c, s.iface, s.chain}); err != nil {
			return out, err
		}
	}
	return "", nil
}

// remove takes a chain out. Best effort: parts of it may not be there.
func (r *Rules) remove(ctx context.Context, chain string) {
	iface := r.read(chain, ruIface)
	dropJump(ctx, r.sys, jump{"", "INPUT", iface, chain})
	dropChain(ctx, r.sys, jump{"", "FORWARD", iface, chain})
	if ctx.Err() == nil {
		_ = os.RemoveAll(filepath.Join(r.state, chain))
	}
}

// rulesWait is how long a server's start waits for its rules.
var rulesWait = 10 * time.Second

// wait returns when the rules in file are in effect (or could not be applied),
// so that nobody gets into a server before them. Without a file there are none.
func (r *Rules) wait(ctx context.Context, file, chain string) {
	for end := time.Now().Add(rulesWait); ctx.Err() == nil; time.Sleep(50 * time.Millisecond) {
		b, err := os.ReadFile(file)
		if err != nil || r.read(chain, ruSum) == firewall.Hash(string(b)) {
			return
		}
		if time.Now().After(end) {
			r.say("vpn: the access rules in %s were not applied within %s", file, rulesWait)
			return
		}
	}
}

// Stop leaves the rules: servers may still be up.
func (r *Rules) Stop(context.Context) {}

// RemoveAll takes every chain out: on the host's network they would outlive
// the container. For when its servers have stopped.
func (r *Rules) RemoveAll(ctx context.Context) {
	for _, chain := range r.known() {
		r.remove(ctx, chain)
	}
}

// known are the chains there is state of.
func (r *Rules) known() []string {
	entries, _ := os.ReadDir(r.state)
	var out []string
	for _, e := range entries {
		if e.IsDir() {
			out = append(out, e.Name())
		}
	}
	return out
}

func (r *Rules) read(chain, name string) string {
	b, _ := os.ReadFile(filepath.Join(r.state, chain, name))
	return string(b)
}
