package vpnd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/shuricksumy/trapdoor/internal/firewall"
)

// fakeIptables knows chains and jumps like iptables does.
type fakeIptables struct {
	devices []Device
	chains  map[string]string // chain → the rules it was restored from
	jumps   []string          // "INPUT -i wg0 -j TD-wg0", the first one first
	ran     int
}

func (f *fakeIptables) Devices() []Device { return f.devices }
func (f *fakeIptables) Has(string) bool   { return true }
func (f *fakeIptables) Script(context.Context, string, []string) (string, error) {
	return "", errors.New("not used")
}
func (f *fakeIptables) Run(_ context.Context, name string, args ...string) (string, error) {
	f.ran++
	if name == "iptables-restore" {
		b, err := os.ReadFile(args[len(args)-1])
		if err != nil || strings.Contains(string(b), "bogus") {
			return "iptables-restore v1.8:\nline 3 failed", errors.New("exit status 1")
		}
		for line := range strings.Lines(string(b)) {
			if chain, ok := strings.CutPrefix(line, ":"); ok {
				chain, _, _ = strings.Cut(chain, " ")
				f.chains[chain] = string(b)
			}
		}
		return "", nil
	}
	table := ""
	if args[0] == "-t" {
		table, args = args[1]+" ", args[2:]
	}
	chain := args[len(args)-1]
	switch args[0] {
	case "-I":
		if _, ok := f.chains[chain]; !ok {
			return "No chain/target/match by that name.", errors.New("exit status 2")
		}
		f.jumps = slices.Insert(f.jumps, 0, table+args[1]+" "+strings.Join(args[3:], " "))
		return "", nil
	case "-C", "-D":
		i := slices.Index(f.jumps, table+strings.Join(args[1:], " "))
		if i < 0 {
			return "Bad rule", errors.New("exit status 1")
		}
		if args[0] == "-D" {
			f.jumps = slices.Delete(f.jumps, i, i+1)
		}
	case "-X":
		for _, j := range f.jumps {
			if strings.HasSuffix(j, " "+chain) {
				return "Too many links", errors.New("exit status 1")
			}
		}
		delete(f.chains, chain)
	}
	return "", nil
}

type rulesEnv struct {
	*Rules
	t    *testing.T
	sys  *fakeIptables
	root string
	said []string
}

func newRulesEnv(t *testing.T) *rulesEnv {
	e := &rulesEnv{t: t, root: t.TempDir(), sys: &fakeIptables{chains: map[string]string{}}}
	e.restart()
	return e
}

// restart: the process was started again, in the same container.
func (e *rulesEnv) restart() {
	e.Rules = NewRules(Dirs{OpenVPN: e.root + "/ovpn", Servers: e.root + "/ovpn/servers", WireGuard: e.root + "/wg", AmneziaWG: e.root + "/awg"},
		e.sys, func(f string, a ...any) { e.said = append(e.said, fmt.Sprintf(f, a...)) }, e.root+"/state")
}

func (e *rulesEnv) write(path, content string) {
	e.t.Helper()
	path = filepath.Join(e.root, path)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		e.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		e.t.Fatal(err)
	}
}

func (e *rulesEnv) delete(path string) {
	e.t.Helper()
	if err := os.RemoveAll(filepath.Join(e.root, path)); err != nil {
		e.t.Fatal(err)
	}
}

// policy writes what the agent would, and returns it.
func (e *rulesEnv) policy(path, chain, to string) string {
	e.t.Helper()
	r := firewall.RenderChain(chain, firewall.Policy{Enabled: true, Default: firewall.Deny,
		Rules: []firewall.Rule{{To: to, Proto: firewall.ProtoAny, Action: firewall.Allow}}}, firewall.Clients{}).Rules
	e.write(path, r)
	return r
}

func (e *rulesEnv) status(path, want string) {
	e.t.Helper()
	b, _ := os.ReadFile(filepath.Join(e.root, path))
	if got := strings.TrimSpace(string(b)); got != want {
		e.t.Fatalf("%s = %q, want %q", path, got, want)
	}
}

func (e *rulesEnv) jumps(want ...string) {
	e.t.Helper()
	got := slices.Sorted(slices.Values(e.sys.jumps))
	slices.Sort(want)
	if !slices.Equal(got, want) {
		e.t.Fatalf("jumps %q, want %q", got, want)
	}
}

func TestRulesOfEveryServer(t *testing.T) {
	e := newRulesEnv(t)
	first := e.policy("ovpn/trapdoor-firewall.rules", "TD-FWD", "10.8.0.1")
	work := e.policy("ovpn/servers/work/trapdoor-firewall.rules", "TD-work", "10.9.0.1")
	e.write("ovpn/servers/work/trapdoor.json", "{}")
	wg := e.policy("wg/wg0.rules", "TD-wg0", "10.10.0.1")
	e.write("wg/wg0.json", "{}")
	awg := e.policy("awg/awg0.rules", "TD-awg0", "10.11.0.1")
	e.write("awg/awg0.json", "{}")
	// Not trapdoor's servers.
	e.policy("wg/other.rules", "TD-other", "10.12.0.1")
	e.policy("ovpn/servers/other/trapdoor-firewall.rules", "TD-other", "10.12.0.1")

	e.Sync(t.Context()) // no device is there yet: the rules come first
	e.status("ovpn/trapdoor-firewall.status", "ok "+firewall.Hash(first))
	e.status("ovpn/servers/work/trapdoor-firewall.status", "ok "+firewall.Hash(work))
	e.status("wg/wg0.fwstatus", "ok "+firewall.Hash(wg))
	e.status("awg/awg0.fwstatus", "ok "+firewall.Hash(awg))
	// What docker/vpn-entrypoint.sh waits for.
	e.status("state/TD-wg0/sum", firewall.Hash(wg))
	e.jumps("INPUT -i tun+ -j TD-FWD", "FORWARD -i tun+ -j TD-FWD", "INPUT -i work -j TD-work", "FORWARD -i work -j TD-work",
		"INPUT -i wg0 -j TD-wg0", "FORWARD -i wg0 -j TD-wg0", "INPUT -i awg0 -j TD-awg0", "FORWARD -i awg0 -j TD-awg0")
	want := []string{"openvpn: access rules applied", "work: access rules applied", "wireguard wg0: access rules applied", "amneziawg awg0: access rules applied"}
	if !slices.Equal(e.said, want) {
		t.Fatalf("said %q", e.said)
	}

	// Nothing to do: nothing runs, also in a new process.
	e.sys.ran = 0
	e.Sync(t.Context())
	e.restart()
	e.Sync(t.Context())
	if e.sys.ran != 0 {
		t.Fatalf("%d commands without a change", e.sys.ran)
	}

	// A change replaces the chain; the jumps are there once.
	wg = e.policy("wg/wg0.rules", "TD-wg0", "10.10.0.99")
	e.Sync(t.Context())
	e.status("wg/wg0.fwstatus", "ok "+firewall.Hash(wg))
	if e.sys.chains["TD-wg0"] != wg || len(e.sys.jumps) != 8 {
		t.Fatalf("chain %q, jumps %q", e.sys.chains["TD-wg0"], e.sys.jumps)
	}
}

func TestRulesError(t *testing.T) {
	e := newRulesEnv(t)
	good := e.policy("ovpn/trapdoor-firewall.rules", "TD-FWD", "10.8.0.1")
	e.Sync(t.Context())
	e.write("ovpn/trapdoor-firewall.rules", "bogus\n")
	e.Sync(t.Context())
	// One line: the agent reads it as one.
	e.status("ovpn/trapdoor-firewall.status", "error "+firewall.Hash("bogus\n")+" iptables-restore v1.8: line 3 failed")
	if e.sys.chains["TD-FWD"] != good {
		t.Fatal("the old rules must hold when new ones fail")
	}
	e.sys.ran = 0
	e.Sync(t.Context())
	if e.sys.ran != 0 {
		t.Fatal("failed rules are tried again without a change")
	}
	e.policy("ovpn/trapdoor-firewall.rules", "TD-FWD", "10.8.0.1")
	e.Sync(t.Context())
	e.status("ovpn/trapdoor-firewall.status", "ok "+firewall.Hash(good))
}

func TestRulesRemovedServer(t *testing.T) {
	e := newRulesEnv(t)
	e.policy("ovpn/trapdoor-firewall.rules", "TD-FWD", "10.8.0.1")
	e.policy("wg/wg0.rules", "TD-wg0", "10.10.0.1")
	e.write("wg/wg0.json", "{}")
	e.sys.devices = []Device{{Name: "wg0"}}
	e.Sync(t.Context())

	// Its device is still up: so are its rules.
	e.delete("wg/wg0.json")
	e.delete("wg/wg0.rules")
	e.Sync(t.Context())
	if len(e.sys.jumps) != 4 {
		t.Fatalf("rules gone before the device: %q", e.sys.jumps)
	}
	e.sys.devices = nil
	e.Sync(t.Context())
	e.jumps("INPUT -i tun+ -j TD-FWD", "FORWARD -i tun+ -j TD-FWD")
	if _, ok := e.sys.chains["TD-wg0"]; ok {
		t.Fatal("chain left")
	}
	e.status("wg/wg0.fwstatus", "")

	// The first server's stay, even without their file.
	e.delete("ovpn")
	e.Sync(t.Context())
	if len(e.sys.jumps) != 2 {
		t.Fatalf("the first server's rules are gone: %q", e.sys.jumps)
	}
	e.restart() // the container stops: a new process takes everything out
	e.RemoveAll(t.Context())
	if len(e.sys.jumps) != 0 || len(e.sys.chains) != 0 || len(e.known()) != 0 {
		t.Fatalf("left: %q %q", e.sys.jumps, e.known())
	}
}

// The rules stay when the process ends, and a slow script does not hold up a change.
func TestRunKeepsRules(t *testing.T) {
	e := newRulesEnv(t)
	e.write("wg/wg0.json", "{}")
	e.policy("wg/wg0.rules", "TD-wg0", "10.10.0.1")
	e.write("wg/wg0.scripts.env", "SERVER_ID=wg0\nTYPE=wireguard\nIFACE=wg0\n")
	e.write("wg/wg0.up.sh", "sleep 20\n")
	slow := &scriptSystem{devices: []Device{{Name: "wg0", Index: 1, Ready: true}}}
	say := func(string, ...any) {}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		Run(ctx, []Part{e.Rules}, []Part{NewScripts(e.dirs, slow, say, e.root+"/scripts", ""), NewShaping(e.dirs, slow, say)})
		close(done)
	}()
	wait := func(sum string) {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
			if b, _ := os.ReadFile(e.root + "/wg/wg0.fwstatus"); strings.TrimSpace(string(b)) == "ok "+sum {
				return
			}
		}
		t.Fatal("rules not applied while a script runs")
	}
	b, _ := os.ReadFile(e.root + "/wg/wg0.rules")
	wait(firewall.Hash(string(b)))
	wait(firewall.Hash(e.policy("wg/wg0.rules", "TD-wg0", "10.10.0.7")))
	cancel()
	<-done
	if len(e.sys.jumps) != 2 {
		t.Fatalf("rules gone with the process: %q", e.sys.jumps)
	}
}
