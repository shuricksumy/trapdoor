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

	"github.com/shuricksumy/trapdoor/internal/shaping"
)

type fakeSystem struct {
	devices []Device
	ran     []string
	fail    string // output of a failing script
	noTC    bool
}

func (f *fakeSystem) Devices() []Device { return f.devices }
func (f *fakeSystem) Script(ctx context.Context, path string, env []string) (string, error) {
	return f.Run(ctx, "sh", append(env, path)...)
}
func (f *fakeSystem) Has(name string) bool { return name != "tc" || !f.noTC }
func (f *fakeSystem) Run(_ context.Context, name string, args ...string) (string, error) {
	f.ran = append(f.ran, name+" "+strings.Join(args, " "))
	if name == "sh" && f.fail != "" {
		return f.fail, errors.New("exit status 2")
	}
	return "", nil
}

// take returns what ran since the last call.
func (f *fakeSystem) take() []string {
	r := f.ran
	f.ran = nil
	return r
}

type shapingEnv struct {
	*Shaping
	t    *testing.T
	sys  *fakeSystem
	log  []string
	dirs Dirs
}

func newShapingEnv(t *testing.T) *shapingEnv {
	root := t.TempDir()
	e := &shapingEnv{t: t, sys: &fakeSystem{}, dirs: Dirs{
		OpenVPN: filepath.Join(root, "openvpn"), Servers: filepath.Join(root, "openvpn", "servers"),
		WireGuard: filepath.Join(root, "wg"), AmneziaWG: filepath.Join(root, "awg"),
	}}
	for _, d := range []string{filepath.Join(e.dirs.Servers, "work"), e.dirs.WireGuard, e.dirs.AmneziaWG} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	e.Shaping = NewShaping(e.dirs, e.sys, func(f string, a ...any) { e.log = append(e.log, fmt.Sprintf(f, a...)) })
	return e
}

// script writes what the agent would, and returns its checksum.
func (e *shapingEnv) script(path, iface, id string, down int64) string {
	e.t.Helper()
	s, _ := shaping.Render(iface, shaping.IFB(id), nil, shaping.Link{Down: down})
	if err := os.WriteFile(path, []byte(s), 0o600); err != nil {
		e.t.Fatal(err)
	}
	return shaping.Hash(s)
}

// expect syncs and checks which commands ran and what the agent is told.
func (e *shapingEnv) expect(what, file, status string, ran ...string) {
	e.t.Helper()
	e.Sync(context.Background())
	if got := e.sys.take(); !slices.Equal(got, ran) {
		e.t.Errorf("%s: ran %q, want %q", what, got, ran)
	}
	got, _ := os.ReadFile(strings.TrimSuffix(file, ".sh") + ".status")
	if strings.TrimSpace(string(got)) != status {
		e.t.Errorf("%s: status %q, want %q", what, got, status)
	}
}

func TestShapingFollowsFileAndDevice(t *testing.T) {
	e := newShapingEnv(t)
	file := filepath.Join(e.dirs.OpenVPN, "trapdoor-shaping.sh")
	sum := e.script(file, "tun+", "openvpn", 1000)

	e.sys.devices = []Device{{"lo", 1, true}, {"tunnel", 2, true}, {"eth0", 3, true}}
	e.expect("no device yet", file, "waiting "+sum)
	e.sys.devices = append(e.sys.devices, Device{"tun0", 4, true}, Device{"tun1", 5, true})
	e.expect("device up", file, "ok "+sum, "sh "+file+" tun0")
	e.expect("nothing new", file, "ok "+sum)

	sum = e.script(file, "tun+", "openvpn", 2000)
	e.expect("new limits", file, "ok "+sum, "sh "+file+" tun0")
	e.sys.devices[3].Index = 9
	e.expect("device recreated", file, "ok "+sum, "sh "+file+" tun0")
	e.sys.devices = e.sys.devices[:3]
	e.expect("server stopped", file, "waiting "+sum)
	e.sys.devices = append(e.sys.devices, Device{"tun0", 9, true})
	e.expect("server back", file, "ok "+sum, "sh "+file+" tun0")

	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	e.expect("limits cleared", file, "ok "+sum, "tc qdisc del dev tun0 root", "tc qdisc del dev tun0 ingress", "ip link del tq-openvpn")
	e.expect("only once", file, "ok "+sum)
	if last := e.log[len(e.log)-1]; last != "tun0: speed limits removed" {
		t.Errorf("log: %q", last)
	}
}

func TestShapingEveryKindOfServer(t *testing.T) {
	e := newShapingEnv(t)
	files := map[string]string{
		"work": filepath.Join(e.dirs.Servers, "work", "trapdoor-shaping.sh"),
		"wg0":  filepath.Join(e.dirs.WireGuard, "wg0.shaping.sh"),
		"awg0": filepath.Join(e.dirs.AmneziaWG, "awg0.shaping.sh"),
	}
	want := []string{}
	for i, id := range []string{"work", "wg0", "awg0"} {
		e.script(files[id], id, id, 1000)
		e.sys.devices = append(e.sys.devices, Device{id + "0", 10 + i, true}, Device{id, 20 + i, true}) // "wg00" is another device
		want = append(want, "sh "+files[id]+" "+id)
	}
	e.Sync(context.Background())
	if got := e.sys.take(); !slices.Equal(got, want) {
		t.Errorf("ran %q, want %q", got, want)
	}
	// The container stops: nothing may stay on the host's network.
	e.Stop(context.Background())
	got := strings.Join(e.sys.take(), "\n")
	for id := range files {
		for _, c := range []string{"tc qdisc del dev " + id + " root", "tc qdisc del dev " + id + " ingress", "ip link del tq-" + id} {
			if !strings.Contains(got, c) {
				t.Errorf("stop did not run %q", c)
			}
		}
	}
}

func TestShapingErrors(t *testing.T) {
	e := newShapingEnv(t)
	file := filepath.Join(e.dirs.WireGuard, "wg0.shaping.sh")
	sum := e.script(file, "wg0", "wg0", 1000)
	e.sys.devices = []Device{{"wg0", 3, true}}

	e.sys.noTC = true
	e.expect("no tc", file, "error "+sum+" tc is not installed in the VPN container (iproute2-tc)")
	e.sys.noTC, e.sys.fail = false, "first\nError: Specified qdisc kind is unknown.\nWe have an error"
	e.expect("script fails", file, "error "+sum+" Error: Specified qdisc kind is unknown. We have an error", "sh "+file+" wg0")
	e.expect("not every second", file, "error "+sum+" Error: Specified qdisc kind is unknown. We have an error")
	e.sys.fail = ""
	sum = e.script(file, "wg0", "wg0", 2000)
	e.expect("fixed", file, "ok "+sum, "sh "+file+" wg0")
}

// The real thing around it: a script that is run, and the loop's end.
func TestRunAppliesAndCleansUp(t *testing.T) {
	e := newShapingEnv(t)
	e.sys.devices = []Device{{"wg0", 3, true}}
	e.script(filepath.Join(e.dirs.WireGuard, "wg0.shaping.sh"), "wg0", "wg0", 1000)
	ctx, cancel := context.WithCancel(context.Background())
	stop := func(string, ...any) { cancel() } // once it is applied
	Run(ctx, []Part{NewRules(e.dirs, e.sys, func(string, ...any) {}, t.TempDir()), NewScripts(e.dirs, e.sys, stop, t.TempDir(), ""), NewShaping(e.dirs, e.sys, stop)})
	if got := e.sys.take(); len(got) != 4 || !strings.HasPrefix(got[0], "sh ") || got[3] != "ip link del tq-wg0" {
		t.Errorf("ran %q", got)
	}
	if out, err := (Linux{}).Run(context.Background(), "sh", "-c", "echo out; echo err >&2; exit 3"); err == nil || out != "out\nerr" {
		t.Errorf("%q, %v", out, err)
	}
}
