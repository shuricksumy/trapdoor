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

// fakeWG is a machine with wg, wg-quick, ip and iptables.
type fakeWG struct {
	up       map[string]string // interface → the configuration it has
	routes   []string          // "192.168.1.0/24 wg0"
	nat      []string          // "10.9.0.1/24 eth0"
	ran      []string          // what changes something
	iface    string            // the default route's
	noTools  bool
	noRoute  bool
	quickErr string
}

func (f *fakeWG) Has(string) bool { return !f.noTools }
func (f *fakeWG) Script(context.Context, string, []string) (string, error) {
	return "", errors.New("not used")
}
func (f *fakeWG) Devices() []Device {
	out := []Device{{Name: "eth0"}}
	for n := range f.up {
		out = append(out, Device{Name: n, Ready: true})
	}
	return out
}

func (f *fakeWG) Run(_ context.Context, name string, args ...string) (string, error) {
	bad := errors.New("exit status 1")
	line := name + " " + strings.Join(args, " ")
	id := strings.TrimSuffix(filepath.Base(args[len(args)-1]), ".conf")
	drop := func(id string) {
		delete(f.up, id)
		f.routes = slices.DeleteFunc(f.routes, func(r string) bool { return strings.HasSuffix(r, " "+id) })
	}
	switch strings.TrimPrefix(name, "a") {
	case "wg-quick":
		b, _ := os.ReadFile(args[1])
		if args[0] == "strip" {
			return "stripped\n" + string(b), nil
		}
		f.ran = append(f.ran, name+" "+args[0]+" "+id)
		if args[0] == "down" {
			drop(id)
			return "", nil
		}
		if f.quickErr != "" {
			return "[#] ip link add\n" + f.quickErr, bad
		}
		f.up[id] = string(b)
		_, nets := parseWG(b)
		for _, p := range nets {
			f.routes = append(f.routes, p.String()+" "+id)
		}
		return "", nil
	case "wg":
		if args[0] == "show" {
			return "PRIVATE\tpub\t51820\toff\nclient\tPSK\t203.0.113.7:4711\t10.9.0.2/32\t1700000000\t1\t2\toff", nil
		}
		f.ran = append(f.ran, name+" syncconf "+args[1])
		b, err := os.ReadFile(args[2])
		if err != nil || strings.Contains(string(b), "bogus") {
			return "Line unrecognized: `bogus'\nConfiguration parsing error", bad
		}
		f.up[args[1]] = strings.TrimSpace(strings.TrimPrefix(string(b), "stripped\n")) + "\n"
		return "", nil
	case "ip":
		switch {
		case line == "ip route show default":
			if f.iface == "" {
				return "", nil
			}
			return "default via 172.17.0.1 dev " + f.iface, nil
		case args[0] == "link":
			f.ran = append(f.ran, line)
			drop(id)
		case args[1] == "add":
			if f.noRoute {
				return "RTNETLINK answers: File exists", bad
			}
			f.routes = append(f.routes, args[2]+" "+args[4])
		case args[1] == "del":
			f.routes = slices.DeleteFunc(f.routes, func(r string) bool { return r == args[2]+" "+args[4] })
		}
		return "", nil
	case "iptables":
		rule := args[5] + " " + args[7]
		i := slices.Index(f.nat, rule)
		switch {
		case args[2] == "-A":
			f.nat = append(f.nat, rule)
		case i < 0:
			return "Bad rule", bad
		case args[2] == "-D":
			f.nat = slices.Delete(f.nat, i, i+1)
		}
		return "", nil
	}
	return "", fmt.Errorf("unexpected %s", line)
}

type wgEnv struct {
	*WireGuard
	t     *testing.T
	sys   *fakeWG
	root  string
	said  []string
	rules *Rules
}

func newWGEnv(t *testing.T) *wgEnv {
	e := &wgEnv{t: t, root: t.TempDir(), sys: &fakeWG{up: map[string]string{}, iface: "eth0"}}
	if err := os.MkdirAll(e.root+"/awg", 0o755); err != nil {
		t.Fatal(err)
	}
	e.restart(NAT{})
	return e
}

func (e *wgEnv) hear(f string, a ...any) { e.said = append(e.said, fmt.Sprintf(f, a...)) }

// restart: the process was started again, in the same container.
func (e *wgEnv) restart(nat NAT) {
	dirs := Dirs{WireGuard: e.root, AmneziaWG: e.root + "/awg"}
	e.rules = NewRules(dirs, e.sys, e.hear, e.root+"/rules")
	e.WireGuard = NewWireGuard(dirs, e.sys, e.hear, e.root+"/state", nat, e.rules)
}

func (e *wgEnv) put(name, content string) {
	e.t.Helper()
	if err := os.WriteFile(filepath.Join(e.root, name), []byte(content), 0o600); err != nil {
		e.t.Fatal(err)
	}
}

func (e *wgEnv) delete(names ...string) {
	e.t.Helper()
	for _, n := range names {
		if err := os.Remove(filepath.Join(e.root, n)); err != nil {
			e.t.Fatal(err)
		}
	}
}

func (e *wgEnv) get(name string) string {
	b, _ := os.ReadFile(filepath.Join(e.root, name))
	return string(b)
}

// conf writes wg0 with an address and a client with these networks.
func (e *wgEnv) conf(address string, nets ...string) string {
	e.t.Helper()
	c := "[Interface]\nPrivateKey = k=\nAddress = " + address + "\n\n[Peer]\nPublicKey = p=\nAllowedIPs = " + strings.Replace(address, ".1/24", ".2/32", 1)
	for _, n := range nets {
		c += ", " + n
	}
	e.put("wg0.conf", c+"\n")
	e.put("wg0.json", "{}")
	return c + "\n"
}

// expect syncs and checks what was changed and said.
func (e *wgEnv) expect(what string, ran, said []string) {
	e.t.Helper()
	e.sys.ran, e.said = nil, nil
	e.Sync(e.t.Context())
	if !slices.Equal(e.sys.ran, ran) || !slices.Equal(e.said, said) {
		e.t.Fatalf("%s: ran %q, said %q", what, e.sys.ran, e.said)
	}
}

func (e *wgEnv) has(what string, routes, nat []string) {
	e.t.Helper()
	if !slices.Equal(e.sys.routes, routes) || !slices.Equal(e.sys.nat, nat) {
		e.t.Fatalf("%s: routes %q, NAT %q", what, e.sys.routes, e.sys.nat)
	}
}

func TestWireGuard(t *testing.T) {
	e := newWGEnv(t)
	e.put("mine.conf", "[Interface]\n") // not trapdoor's
	e.conf("10.9.0.1/24", "192.168.1.0/24")
	e.expect("start", []string{"wg-quick up wg0"}, []string{"wireguard wg0: up (10.9.0.1/24)", "wireguard wg0: NAT on"})
	nat := []string{"10.9.0.1/24 eth0"}
	e.has("start", []string{"192.168.1.0/24 wg0"}, nat)
	if got, want := e.get("wg0.dump"), "(hidden)\tpub\t51820\toff\nclient\t(hidden)\t203.0.113.7:4711\t10.9.0.2/32\t1700000000\t1\t2\toff\n"; got != want {
		t.Fatalf("dump %q", got)
	}

	e.expect("no change", nil, nil)
	e.restart(NAT{})
	e.expect("another process", nil, nil)
	e.sys.nat = nil // somebody flushed the rules
	e.expect("NAT gone", nil, nil)
	e.has("NAT back", []string{"192.168.1.0/24 wg0"}, nat)

	// A client's networks: nobody is disconnected, the routes follow.
	c := e.conf("10.9.0.1/24", "192.168.2.0/24", "0.0.0.0/0")
	e.expect("clients changed", []string{"wg syncconf wg0"}, []string{"wireguard wg0: peers updated"})
	e.has("clients changed", []string{"192.168.2.0/24 wg0"}, nat)
	if e.sys.up["wg0"] != c {
		t.Fatalf("has %q", e.sys.up["wg0"])
	}
	if left, _ := filepath.Glob(e.root + "/state/wg/*.strip"); left != nil {
		t.Fatal("the private key was left behind")
	}
	e.sys.noRoute = true
	e.conf("10.9.0.1/24", "192.168.2.0/24", "172.17.0.0/16")
	e.expect("a network the server has itself", []string{"wg syncconf wg0"},
		[]string{"wireguard wg0: no route to 172.17.0.0/16: RTNETLINK answers: File exists", "wireguard wg0: peers updated"})

	e.conf("10.9.5.1/24")
	e.expect("another address", []string{"wg-quick down wg0", "wg-quick up wg0"}, []string{"wireguard wg0: restarted (10.9.5.1/24)"})
	nat = []string{"10.9.5.1/24 eth0"}
	e.has("another address", nil, nat)

	e.put("wg0.nonat", "")
	e.expect("NAT off", nil, []string{"wireguard wg0: NAT off"})
	e.has("NAT off", nil, nil)
	e.delete("wg0.nonat")
	e.expect("NAT on", nil, []string{"wireguard wg0: NAT on"})
	e.sys.iface = "eth1"
	e.expect("another way out", nil, nil)
	e.has("another way out", nil, []string{"10.9.5.1/24 eth1"})

	delete(e.sys.up, "wg0")
	e.expect("interface gone", []string{"wg-quick up wg0"}, []string{"wireguard wg0: up (10.9.5.1/24)"})

	e.put("wg0.stopped", "")
	e.expect("stopped", []string{"wg-quick down wg0"}, []string{"wireguard wg0: stopped"})
	e.has("stopped", nil, nil)
	if e.get("wg0.dump") != "" {
		t.Fatal("a stopped server has a dump")
	}
	e.expect("still stopped", nil, nil)
	e.delete("wg0.stopped")
	e.expect("started", []string{"wg-quick up wg0"}, []string{"wireguard wg0: up (10.9.5.1/24)"})

	e.delete("wg0.conf", "wg0.json")
	e.expect("removed", []string{"ip link del wg0"}, []string{"wireguard wg0: removed"})
	e.has("removed", nil, nil)
	if e.get("wg0.dump") != "" || len(e.known()) != 0 {
		t.Fatal("something is left")
	}
}

func TestWireGuardErrors(t *testing.T) {
	e := newWGEnv(t)
	e.sys.quickErr = "RTNETLINK answers: Address in use"
	e.conf("10.9.0.1/24")
	e.expect("does not start", []string{"wg-quick up wg0"}, []string{"wireguard wg0: RTNETLINK answers: Address in use"})
	if e.get("wg0.error") != "RTNETLINK answers: Address in use\n" {
		t.Fatalf("error %q", e.get("wg0.error"))
	}
	e.expect("not tried again", nil, nil)
	e.sys.quickErr = ""
	good := e.conf("10.9.0.1/24", "192.168.1.0/24")
	e.expect("changed", []string{"wg-quick up wg0"}, []string{"wireguard wg0: up (10.9.0.1/24)", "wireguard wg0: NAT on"})
	if e.get("wg0.error") != "" {
		t.Fatal("the error is still there")
	}

	// A bad change: the clients stay connected with what was there.
	e.conf("10.9.0.1/24", "bogus")
	e.expect("bad change", []string{"wg syncconf wg0"}, []string{"wireguard wg0: Configuration parsing error"})
	if e.sys.up["wg0"] != good {
		t.Fatal("the good configuration is gone")
	}
	e.conf("10.9.0.1/24", "192.168.1.0/24")
	e.expect("taken back", nil, nil)
	if e.get("wg0.error") != "" {
		t.Fatal("the error is still there")
	}
}

func TestWireGuardNAT(t *testing.T) {
	e := newWGEnv(t)
	e.sys.iface = ""
	e.conf("10.9.0.1/24")
	e.expect("no default route", []string{"wg-quick up wg0"}, []string{"wireguard wg0: up (10.9.0.1/24)",
		"vpn: no default route to NAT WireGuard / AmneziaWG clients through; set VPN_NAT_IFACE"})
	e.expect("said once", nil, nil)
	e.restart(NAT{Iface: "bond0"})
	e.expect("VPN_NAT_IFACE", nil, []string{"wireguard wg0: NAT on"})
	e.has("VPN_NAT_IFACE", nil, []string{"10.9.0.1/24 bond0"})
	e.restart(NAT{Off: true})
	e.expect("VPN_NAT_SUBNET empty", nil, []string{"wireguard wg0: NAT off"})
	e.has("VPN_NAT_SUBNET empty", nil, nil)
}

// On the host's network a killed container leaves its interface.
func TestWireGuardLeftover(t *testing.T) {
	e := newWGEnv(t)
	e.conf("10.9.0.1/24")
	e.sys.up["wg0"] = "old"
	e.expect("leftover", []string{"wg-quick down wg0", "wg-quick up wg0"}, []string{"wireguard wg0: restarted (10.9.0.1/24)", "wireguard wg0: NAT on"})
	e.Stop(context.Background())
	if len(e.sys.up) != 0 || len(e.sys.nat) != 0 || len(e.known()) != 0 || e.said[len(e.said)-1] != "wg0: down (container stopping)" {
		t.Fatalf("left %v %q, said %q", e.sys.up, e.sys.nat, e.said)
	}
}

func TestWireGuardAfterItsRules(t *testing.T) {
	defer func(d time.Duration) { rulesWait = d }(rulesWait)
	rulesWait = 200 * time.Millisecond
	e := newWGEnv(t)
	e.conf("10.9.0.1/24")
	e.put("wg0.rules", "rules")
	e.expect("nobody applies them", []string{"wg-quick up wg0"}, []string{
		"vpn: the access rules in " + e.root + "/wg0.rules were not applied within 200ms", "wireguard wg0: up (10.9.0.1/24)", "wireguard wg0: NAT on"})

	rulesWait = 10 * time.Second
	e.Stop(context.Background())
	go func() {
		time.Sleep(100 * time.Millisecond)
		if len(e.sys.up) == 0 { // not up before they are
			_ = os.MkdirAll(e.root+"/rules/TD-wg0", 0o755)
			_ = os.WriteFile(e.root+"/rules/TD-wg0/sum", []byte(firewall.Hash("rules")), 0o600)
		}
	}()
	begin := time.Now()
	e.Sync(t.Context())
	if d := time.Since(begin); len(e.sys.up) != 1 || d < 100*time.Millisecond || d > 5*time.Second {
		t.Fatalf("up %v after %s", e.sys.up, d)
	}
}

func TestAmneziaWG(t *testing.T) {
	e := newWGEnv(t)
	e.put("awg/awg0.conf", "[Interface]\nAddress = 10.10.0.1/24\n")
	e.put("awg/awg0.json", "{}")
	e.WireGuard = NewAmneziaWG(Dirs{WireGuard: e.root, AmneziaWG: e.root + "/awg"}, e.sys, e.hear, e.root+"/state", NAT{}, e.rules)
	e.expect("start", []string{"awg-quick up awg0"}, []string{"amneziawg awg0: up (10.10.0.1/24)", "amneziawg awg0: NAT on"})
	e.put("awg/awg0.conf", "[Interface]\nAddress = 10.10.0.1/24\nJc = 4\n")
	e.expect("changed", []string{"awg syncconf awg0"}, []string{"amneziawg awg0: peers updated"})
	e.sys.noTools = true
	e.delete("awg/awg0.conf")
	e.expect("not installed", nil, nil)
}

func TestParseWG(t *testing.T) {
	a, r := parseWG([]byte("[Interface]\nPrivateKey = a=b=\nAddress=10.9.0.1/24, fd00:9::1/64\n[Peer]\n# AllowedIPs = 1.2.3.0/24\n" +
		"AllowedIPs = 10.9.0.7/32, 192.168.1.5/24,fd00:1::/64\n[Peer]\nAllowedIPs = 192.168.1.0/24, 10.0.0.0/8, ::/0, x\n"))
	if want := "[192.168.1.0/24 fd00:1::/64 10.0.0.0/8]"; fmt.Sprint(r) != want {
		t.Errorf("routes %v", r)
	}
	if a != "10.9.0.1/24, fd00:9::1/64" {
		t.Errorf("address %q", a)
	}
}

func TestAlive(t *testing.T) {
	dir := t.TempDir()
	a := NewAlive(Dirs{OpenVPN: dir})
	file := filepath.Join(dir, "trapdoor-vpn.alive")
	age := func() time.Duration {
		fi, err := os.Stat(file)
		if err != nil {
			t.Fatal(err)
		}
		return time.Since(fi.ModTime())
	}
	a.Sync(t.Context())
	age()
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(file, old, old); err != nil {
		t.Fatal(err)
	}
	a.Sync(t.Context()) // done a moment ago
	if age() < time.Minute {
		t.Fatal("written every time")
	}
	a.last = time.Now().Add(-10 * time.Second)
	a.Sync(t.Context())
	if age() > time.Minute {
		t.Fatal("not renewed")
	}
}
