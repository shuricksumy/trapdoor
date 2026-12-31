package vpnd

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// scriptSystem runs scripts for real; devices and routes are made up.
type scriptSystem struct {
	Linux
	devices []Device
}

func (s *scriptSystem) Devices() []Device { return s.devices }
func (s *scriptSystem) Run(_ context.Context, _ string, args ...string) (string, error) {
	if strings.Join(args, " ") == "route show default" {
		return "default via 172.18.0.1 dev eth0 metric 5", nil
	}
	for i, a := range args {
		if a == "dev" {
			return "10.0.0.0/24 src 10.0.0.1 (" + args[i+1] + ")", nil
		}
	}
	return "", nil
}

type scriptsEnv struct {
	*Scripts
	t         *testing.T
	sys       *scriptSystem
	dir, base string
	said      []string
}

// newScriptsEnv has a WireGuard server wg0 whose scripts write to the file "ran".
func newScriptsEnv(t *testing.T) *scriptsEnv {
	dir := t.TempDir()
	e := &scriptsEnv{t: t, sys: &scriptSystem{}, dir: dir, base: filepath.Join(dir, "wg0.")}
	e.restart()
	e.write("scripts.env", "SERVER_ID=wg0\nTYPE=wireguard\nIFACE=wg0\n")
	for _, n := range []string{"scripts-up.sh", "up.sh", "down.sh", "scripts-down.sh"} {
		e.write(n, "echo "+n+` >>"`+dir+`/ran"`+"\n")
	}
	return e
}

// restart: the process was started again, in the same container.
func (e *scriptsEnv) restart() {
	e.Scripts = NewScripts(Dirs{OpenVPN: e.dir + "/ovpn", Servers: e.dir + "/ovpn/servers", WireGuard: e.dir, AmneziaWG: e.dir + "/awg"},
		e.sys, func(f string, a ...any) { e.said = append(e.said, fmt.Sprintf(f, a...)) }, filepath.Join(e.dir, "state"), "")
}

func (e *scriptsEnv) write(name, content string) {
	e.t.Helper()
	if err := os.WriteFile(e.base+name, []byte(content), 0o600); err != nil {
		e.t.Fatal(err)
	}
}

// ran returns what ran since the last call.
func (e *scriptsEnv) ran() []string {
	b, _ := os.ReadFile(e.dir + "/ran")
	_ = os.Remove(e.dir + "/ran")
	return strings.Fields(string(b))
}

// expect syncs and checks which scripts ran and how the answer begins.
func (e *scriptsEnv) expect(what, status string, ran ...string) {
	e.t.Helper()
	e.Sync(context.Background())
	if got := e.ran(); !slices.Equal(got, ran) {
		e.t.Errorf("%s: ran %q, want %q", what, got, ran)
	}
	got, _ := os.ReadFile(e.base + "scripts.status")
	if !strings.HasPrefix(string(got), status) {
		e.t.Errorf("%s: status %q, want %q", what, got, status)
	}
}

var (
	start = []string{"scripts-up.sh", "up.sh"}
	stop  = []string{"down.sh", "scripts-down.sh"}
	both  = append(slices.Clone(stop), start...)
	ready = Device{"wg0", 7, true}
)

func TestScriptsFollowTheInterface(t *testing.T) {
	e := newScriptsEnv(t)
	e.expect("no interface", "inactive")
	e.sys.devices = []Device{{"wg0", 7, false}}
	e.expect("interface without its address yet", "inactive")
	e.sys.devices = []Device{ready}
	e.expect("interface up", "ok ", start...)
	e.expect("nothing new", "ok ")
	e.sys.devices[0].Ready = false
	e.expect("address away for a moment", "ok ")
	e.sys.devices[0].Index = 8
	e.expect("recreated, being set up", "ok ")
	e.sys.devices[0].Ready = true
	e.expect("recreated", "ok ", both...)
	e.sys.devices = nil
	e.expect("interface down", "inactive", stop...)
	e.expect("only once", "inactive")
	if !slices.Contains(e.said, "wg0: scripts applied") || e.said[len(e.said)-1] != "wg0: scripts stopped (interface down)" {
		t.Errorf("log: %q", e.said)
	}
}

// What is undone is what was done: with the stop scripts of that time.
func TestScriptsChangeAndRemoval(t *testing.T) {
	e := newScriptsEnv(t)
	e.sys.devices = []Device{ready}
	e.expect("up", "ok ", start...)
	e.write("down.sh", `echo new-down >>"`+e.dir+`/ran"`+"\n")
	e.expect("changed", "ok ", both...)
	e.restart()
	e.expect("process started again", "ok ")
	for _, n := range []string{"scripts.env", "scripts-up.sh", "up.sh", "down.sh", "scripts-down.sh"} {
		if err := os.Remove(e.base + n); err != nil {
			t.Fatal(err)
		}
	}
	e.expect("server removed", "ok ", "new-down", "scripts-down.sh")
	e.expect("forgotten", "ok ")
	if ids := e.known(); len(ids) != 0 {
		t.Errorf("state left: %q", ids)
	}
}

func TestScriptsFailure(t *testing.T) {
	e := newScriptsEnv(t)
	e.sys.devices = []Device{ready}
	e.write("scripts-up.sh", "echo one; echo two; echo three; echo four >&2; exit 1\n")
	e.expect("start fails: up.sh does not run", "error ")
	b, _ := os.ReadFile(e.base + "scripts.status")
	if !strings.HasSuffix(string(b), " scripts-up.sh: two three four\n") {
		t.Errorf("status %q", b)
	}
	e.expect("not every second", "error ")
	e.write("scripts-up.sh", "true\n")
	e.write("down.sh", "exit 1\n")
	e.expect("fixed: what had begun is undone first", "ok ", "down.sh", "scripts-down.sh", "up.sh")
	e.sys.devices = nil
	e.expect("a failing stop script does not keep the next one", "inactive", "scripts-down.sh")
}

func TestScriptsVariablesAndDirectory(t *testing.T) {
	e := newScriptsEnv(t)
	e.sys.devices = []Device{ready}
	e.write("up.sh", `echo "$SERVER_ID $TYPE $IFACE $SUBNET $NAT_IFACE $(pwd -P)" >"`+e.dir+`/ran"`+"\n")
	dir, _ := filepath.EvalSymlinks(e.dir)
	e.expect("variables", "ok ", "wg0", "wireguard", "wg0", "10.0.0.0/24", "eth0", dir)
}

func TestScriptsContainerStops(t *testing.T) {
	e := newScriptsEnv(t)
	e.sys.devices = []Device{ready}
	ctx, cancel := context.WithCancel(context.Background())
	e.write("up.sh", "sleep 20\n") // still running when the container stops
	time.AfterFunc(300*time.Millisecond, cancel)
	begin := time.Now()
	Run(ctx, []Part{NewRules(e.dirs, e.sys, e.say, t.TempDir()), e.Scripts, NewShaping(e.dirs, e.sys, e.say)})
	if got := e.ran(); !slices.Equal(got, append([]string{"scripts-up.sh"}, stop...)) {
		t.Errorf("ran %q", got)
	}
	if d := time.Since(begin); d > 10*time.Second {
		t.Errorf("took %s", d)
	}
}

func TestLinuxScriptEnds(t *testing.T) {
	defer func(d time.Duration) { maxRun = d }(maxRun)
	path := filepath.Join(t.TempDir(), "x.sh")
	run := func(script string) (string, error) {
		if err := os.WriteFile(path, []byte(script), 0o600); err != nil {
			t.Fatal(err)
		}
		return Linux{}.Script(context.Background(), path, nil)
	}
	// Something left running in the background is no failure and not waited for.
	begin := time.Now()
	if out, err := run("echo ok; sleep 20 &\n"); err != nil || out != "ok" || time.Since(begin) > 10*time.Second {
		t.Errorf("background: %q, %v after %s", out, err, time.Since(begin))
	}
	maxRun = 200 * time.Millisecond
	if out, err := run("echo begun; sleep 20\n"); err == nil || out != "begun\nstopped after 200ms" {
		t.Errorf("too long: %q, %v", out, err)
	}
}
