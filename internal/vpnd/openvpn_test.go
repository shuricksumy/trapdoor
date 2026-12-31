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
)

// ovSystem is fakeDaemons with NAT rules and a default route.
type ovSystem struct {
	fakeDaemons
	nat   []string // "10.8.0.0/255.255.255.0 eth0"
	route string
}

func (f *ovSystem) Run(ctx context.Context, name string, args ...string) (string, error) {
	switch {
	case name == "ip" && args[0] == "route":
		return f.route, nil
	case name != "iptables" || args[len(args)-1] != "MASQUERADE":
		return f.fakeDaemons.Run(ctx, name, args...)
	}
	rule := args[5] + " " + args[7]
	i := slices.Index(f.nat, rule)
	switch {
	case args[2] == "-A":
		f.nat = append(f.nat, rule)
	case i < 0:
		return "Bad rule", errors.New("exit status 1")
	case args[2] == "-D":
		f.nat = slices.Delete(f.nat, i, i+1)
	}
	return "", nil
}

type ovEnv struct {
	*OpenVPN
	t    *testing.T
	sys  *ovSystem
	root string
	said []string
}

func newOVEnv(t *testing.T, nat NAT) *ovEnv {
	a, b := ovAgain, ovEnd
	t.Cleanup(func() { ovAgain, ovEnd = a, b })
	ovEnd = 100 * time.Millisecond
	e := &ovEnv{t: t, root: t.TempDir(), sys: &ovSystem{route: "default via 172.17.0.1 dev eth0"}}
	e.sys.running = map[int]string{}
	e.restart(nat)
	return e
}

// restart: the process was started again, in the same container.
func (e *ovEnv) restart(nat NAT) {
	dirs := Dirs{OpenVPN: e.root, Servers: e.root + "/servers"}
	hear := func(f string, a ...any) {
		e.said = append(e.said, strings.ReplaceAll(fmt.Sprintf(f, a...), e.root, ""))
	}
	e.OpenVPN = NewOpenVPN(dirs, e.sys, hear, e.root+"/state", nat, NewRules(dirs, e.sys, hear, e.root+"/rules"))
}

func (e *ovEnv) write(path, content string) {
	e.t.Helper()
	path = filepath.Join(e.root, path)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		e.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		e.t.Fatal(err)
	}
}

// expect syncs and checks what was said and which programs run.
func (e *ovEnv) expect(what string, running []int, said ...string) {
	e.t.Helper()
	e.said = nil
	e.Sync(e.t.Context())
	var pids []int
	for p := range e.sys.running {
		pids = append(pids, p)
	}
	slices.Sort(pids)
	if !slices.Equal(pids, running) || !slices.Equal(e.said, said) {
		e.t.Fatalf("%s: running %v, said %q", what, e.sys.running, e.said)
	}
}

func (e *ovEnv) hasNAT(want ...string) {
	e.t.Helper()
	if !slices.Equal(e.sys.nat, want) {
		e.t.Fatalf("NAT %q, want %q", e.sys.nat, want)
	}
}

func TestOpenVPN(t *testing.T) {
	e := newOVEnv(t, NAT{Subnet: "auto"})
	e.expect("fresh install", nil, "openvpn: waiting for /server.conf")
	e.expect("said once", nil)

	e.write("server.conf", "port 1194\nserver 10.8.0.0 255.255.255.0 nopool\n")
	e.expect("set up", []int{1}, "openvpn: NAT 10.8.0.0/255.255.255.0 via eth0")
	if got := e.sys.running[1]; got != "openvpn --config "+e.root+"/server.conf" || e.sys.started != filepath.Base(e.root)+" " {
		t.Fatalf("%q in %q", got, e.sys.started)
	}
	e.expect("runs", []int{1})
	e.restart(NAT{Subnet: "auto"})
	e.expect("another process takes it over", []int{1})

	// Added servers, not what trapdoor does not manage.
	e.write("servers/work/server.conf", "server 10.9.0.0 255.255.255.0\n")
	e.write("servers/openvpn/server.conf", "")
	e.write("servers/openvpn/trapdoor.json", "{}")
	e.expect("not managed", []int{1})
	e.write("servers/work/trapdoor.json", "{}")
	e.expect("added", []int{1, 2}, "work: starting OpenVPN", "work: NAT 10.9.0.0/255.255.255.0 via eth0")

	// Restarted by trapdoor, with another subnet.
	e.write("servers/work/server.conf", "server 10.9.9.0 255.255.255.0\n")
	e.sys.end(2, 0)
	e.expect("restart", []int{1, 3}, "work: exited, starting again (restart requested)", "work: NAT 10.9.9.0/255.255.255.0 via eth0")
	e.hasNAT("10.8.0.0/255.255.255.0 eth0", "10.9.9.0/255.255.255.0 eth0")

	// It crashes.
	ovAgain = 150 * time.Millisecond
	e.sys.end(3, 1)
	e.expect("crash", []int{1}, "work: exited with 1, starting again in 0s")
	e.expect("not yet", []int{1})
	time.Sleep(200 * time.Millisecond)
	e.expect("again", []int{1, 4})

	// One that another process started: its exit code is not known.
	e.restart(NAT{Subnet: "auto"})
	e.sys.end(1, 0)
	time.Sleep(200 * time.Millisecond)
	e.expect("taken over, ended", []int{4, 5}, "openvpn: exited, starting again")

	// Stopped in trapdoor. OpenVPN is asked to end here, too.
	e.write("servers/work/trapdoor.stopped", "")
	e.expect("stop", []int{5})
	e.expect("stopped", []int{5}, "work: stopped")
	e.hasNAT("10.8.0.0/255.255.255.0 eth0")
	e.expect("still", []int{5})
	if err := os.Remove(e.root + "/servers/work/trapdoor.stopped"); err != nil {
		t.Fatal(err)
	}
	e.expect("started", []int{5, 6}, "work: starting OpenVPN", "work: NAT 10.9.9.0/255.255.255.0 via eth0")

	// Removed: the agent ends OpenVPN and moves the directory.
	if err := os.RemoveAll(e.root + "/servers/work"); err != nil {
		t.Fatal(err)
	}
	e.expect("still ending", []int{5, 6})
	e.sys.end(6, 0)
	e.expect("removed", []int{5}, "work: removed, stopped")

	e.sys.deaf = true
	e.Stop(context.Background())
	if len(e.sys.running) != 0 || len(e.sys.nat) != 0 || len(e.known()) != 0 {
		t.Fatalf("left %v %q %q", e.sys.running, e.sys.nat, e.known())
	}
}

func TestOpenVPNNAT(t *testing.T) {
	for _, c := range []struct {
		nat   NAT
		route string
		want  []string
	}{
		{NAT{}, "default via 172.17.0.1 dev eth0", nil},
		{NAT{Subnet: "10.0.0.0/8"}, "default via 172.17.0.1 dev eth0", []string{"10.0.0.0/8 eth0", "10.9.0.0/255.255.255.0 eth0"}}, // for the first server only
		{NAT{Subnet: "auto", Iface: "bond0"}, "", []string{"10.8.0.0/255.255.255.0 bond0", "10.9.0.0/255.255.255.0 bond0"}},
		{NAT{Subnet: "auto"}, "", nil},
	} {
		e := newOVEnv(t, c.nat)
		e.sys.route = c.route
		e.write("server.conf", "server 10.8.0.0 255.255.255.0\n")
		e.write("servers/work/server.conf", "server 10.9.0.0 255.255.255.0\n")
		e.write("servers/work/trapdoor.json", "{}")
		e.Sync(t.Context())
		e.hasNAT(c.want...)
		if len(e.sys.running) != 2 { // also without NAT
			t.Errorf("%+v: running %v", c.nat, e.sys.running)
		}
	}
}

func TestOpenVPNDoesNotStart(t *testing.T) {
	e := newOVEnv(t, NAT{})
	e.write("server.conf", "")
	e.sys.noStart = errors.New("no openvpn")
	e.expect("not installed", nil, "openvpn: no openvpn, trying again in 5s")
	e.expect("later", nil)

	// Its access rules come first.
	e = newOVEnv(t, NAT{})
	e.write("server.conf", "")
	e.write("trapdoor-firewall.rules", "rules")
	defer func(d time.Duration) { rulesWait = d }(rulesWait)
	rulesWait = 100 * time.Millisecond
	e.expect("nobody applies them", []int{1}, "vpn: the access rules in /trapdoor-firewall.rules were not applied within 100ms")
	e.sys.end(1, 0)
	e.expect("a restart does not wait", []int{2}, "openvpn: exited, starting again (restart requested)")
}
