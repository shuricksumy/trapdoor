package vpnd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/shuricksumy/trapdoor/internal/firewall"
)

// fakeDaemons is a machine with iptables, devices, routes and programs that go on.
type fakeDaemons struct {
	fakeIptables
	running map[int]string // pid → its command line
	last    int
	dies    bool // OpenVPN exits right away
	deaf    bool // it does not end on SIGTERM
	other   []string
	started string // directory and environment of the last one
	noStart error
	exited  map[int]chan int
}

func (f *fakeDaemons) Run(ctx context.Context, name string, args ...string) (string, error) {
	switch name {
	case "ip":
		switch strings.Join(args[:2], " ") {
		case "tuntap add":
			f.devices = append(f.devices, Device{Name: args[3]})
		case "link del":
			f.devices = slices.DeleteFunc(f.devices, func(d Device) bool { return d.Name == args[2] })
			return "", nil
		}
	case "conntrack":
	default:
		return f.fakeIptables.Run(ctx, name, args...)
	}
	f.other = append(f.other, name+" "+strings.Join(args, " "))
	return "", nil
}

func (f *fakeDaemons) Start(dir string, env []string, name string, args ...string) (int, <-chan int, error) {
	if f.noStart != nil {
		return 0, nil, f.noStart
	}
	f.last++
	f.started = filepath.Base(dir) + " " + strings.Join(env, " ")
	if !f.dies {
		f.running[f.last] = name + " " + strings.Join(args, " ")
	}
	c := make(chan int, 1)
	if f.exited == nil {
		f.exited = map[int]chan int{}
	}
	f.exited[f.last] = c
	return f.last, c, nil
}

func (f *fakeDaemons) Running(pid int, arg string) bool {
	return strings.Contains(f.running[pid], arg)
}

// end lets a program end by itself.
func (f *fakeDaemons) end(pid, code int) {
	delete(f.running, pid)
	f.exited[pid] <- code
}

func (f *fakeDaemons) Signal(pid int, sig syscall.Signal) {
	if sig == syscall.SIGKILL || !f.deaf {
		delete(f.running, pid)
	}
}

type emEnv struct {
	*Emergency
	t    *testing.T
	sys  *fakeDaemons
	root string
	said []string
}

const emTestTag = "0a1b2c"

func newEmEnv(t *testing.T) *emEnv {
	defer func(a, b time.Duration) { t.Cleanup(func() { emSettled, emKill = a, b }) }(emSettled, emKill)
	emSettled, emKill = 0, 100*time.Millisecond
	e := &emEnv{t: t, root: t.TempDir(), sys: &fakeDaemons{running: map[int]string{}}}
	e.sys.chains = map[string]string{}
	e.restart()
	e.write("servers/work/server.conf", "port 1194\n")
	return e
}

// restart: the process was started again, in the same container.
func (e *emEnv) restart() {
	e.Emergency = NewEmergency(Dirs{OpenVPN: e.root, Servers: e.root + "/servers"}, e.sys,
		func(f string, a ...any) { e.said = append(e.said, fmt.Sprintf(f, a...)) }, e.root+"/state", e.root+"/faketime.so")
}

func (e *emEnv) write(path, content string) {
	e.t.Helper()
	path = filepath.Join(e.root, path)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		e.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		e.t.Fatal(err)
	}
}

const emFiles = "servers/work/trapdoor-emergency/"

// ask writes what the agent would and returns the checksum of env.
func (e *emEnv) ask(until time.Time, clock string) string {
	e.t.Helper()
	c := "TDE-" + emTestTag
	e.write(emFiles+"server.conf", "dev tde"+emTestTag+"\n")
	e.write(emFiles+"rules", "*nat\n:"+c+" - [0:0]\n:"+c+"-S - [0:0]\nCOMMIT\n*filter\n:"+c+"-I - [0:0]\n:"+c+"-F - [0:0]\nCOMMIT\n")
	env := fmt.Sprintf("SERVER_ID=work\nTAG=%s\nDEV=tde%s\nADDRESS=10.9.0.7\nPORT=21940\nCLOCK=%s\nUNTIL=%d\n", emTestTag, emTestTag, clock, until.Unix())
	e.write(emFiles+"env", env)
	return firewall.Hash(env)
}

func (e *emEnv) status(want string) {
	e.t.Helper()
	b, _ := os.ReadFile(filepath.Join(e.root, emFiles, "status"))
	if got := strings.TrimSpace(string(b)); got != want {
		e.t.Fatalf("status %q, want %q; said %q", got, want, e.said)
	}
}

// gone: nothing of it is left.
func (e *emEnv) gone() {
	e.t.Helper()
	if len(e.sys.running) != 0 || len(e.sys.jumps) != 0 || len(e.sys.chains) != 0 || len(e.sys.devices) != 0 {
		e.t.Fatalf("left: %v %q %v %v", e.sys.running, e.sys.jumps, e.sys.chains, e.sys.devices)
	}
}

func TestEmergency(t *testing.T) {
	e := newEmEnv(t)
	until := time.Now().Add(10 * time.Minute)
	sum := e.ask(until, "")
	e.Sync(t.Context())
	if len(e.sys.running) != 1 || !strings.HasSuffix(e.sys.running[1], " openvpn --config trapdoor-emergency/server.conf") ||
		!strings.HasPrefix(e.sys.running[1], "timeout ") || e.sys.started != "work " {
		t.Fatalf("running %q in %q", e.sys.running, e.sys.started)
	}
	e.status("") // not before it runs for a while
	e.Sync(t.Context())
	e.status("ok " + sum)
	if want := []string{"ip tuntap add dev tde0a1b2c mode tun", "ip link set tde0a1b2c up", "ip route replace 10.9.0.7/32 dev tde0a1b2c"}; !slices.Equal(e.sys.other, want) {
		t.Fatalf("ran %q", e.sys.other)
	}
	// The way to it is opened last, when the filter is in place.
	want := []string{"nat PREROUTING -j TDE-0a1b2c", "nat POSTROUTING -j TDE-0a1b2c-S", "INPUT -j TDE-0a1b2c-I", "FORWARD -j TDE-0a1b2c-F"}
	if !slices.Equal(e.sys.jumps, want) {
		t.Fatalf("jumps %q", e.sys.jumps)
	}

	// A new process takes it over.
	e.sys.ran, e.sys.other = 0, nil
	e.restart()
	e.Sync(t.Context())
	if e.sys.last != 1 || e.sys.ran != 0 || e.sys.other != nil {
		t.Fatalf("started %d times, ran %d, %q", e.sys.last, e.sys.ran, e.sys.other)
	}

	// Attempts to forget: once, and only what is an address.
	e.write(emFiles+"stale", "203.0.113.7 4711 1700000000\nx y z\n")
	e.Sync(t.Context())
	e.Sync(t.Context())
	if want := []string{"conntrack -D -p udp -s 203.0.113.7 --sport 4711", "conntrack -D -p tcp -s 203.0.113.7 --sport 4711"}; !slices.Equal(e.sys.other, want) {
		t.Fatalf("ran %q", e.sys.other)
	}

	// New rules (another address) do not restart it; a longer time does.
	b, _ := os.ReadFile(filepath.Join(e.root, emFiles, "rules"))
	e.write(emFiles+"rules", string(b)+"# more\n")
	e.Sync(t.Context())
	if e.sys.last != 1 || !strings.HasSuffix(e.sys.chains["TDE-0a1b2c"], "# more\n") || len(e.sys.jumps) != 4 {
		t.Fatalf("started %d times, %q", e.sys.last, e.sys.jumps)
	}
	sum = e.ask(until.Add(time.Hour), "")
	e.Sync(t.Context())
	e.Sync(t.Context())
	e.status("ok " + sum)
	if e.sys.last != 2 || len(e.sys.running) != 1 {
		t.Fatalf("running %q", e.sys.running)
	}

	// Rules that cannot be applied leave the ones before, and the device connected.
	e.write(emFiles+"rules", "bogus")
	e.Sync(t.Context())
	e.status("error " + sum + " iptables-restore v1.8: line 3 failed")
	if len(e.sys.running) != 1 || len(e.sys.jumps) != 4 {
		t.Fatalf("running %q, jumps %q", e.sys.running, e.sys.jumps)
	}

	// The agent ends it.
	e.sys.other = nil
	if err := os.RemoveAll(filepath.Join(e.root, emFiles)); err != nil {
		t.Fatal(err)
	}
	e.sys.deaf = true // ended all the same
	e.Sync(t.Context())
	e.gone()
	if !slices.Contains(e.sys.other, "conntrack -D -p udp --reply-port-src 21940") || e.said[len(e.said)-1] != "work: emergency access off" {
		t.Fatalf("ran %q, said %q", e.sys.other, e.said)
	}
	if left, _ := os.ReadDir(e.root + "/state"); len(left) != 0 {
		t.Fatalf("state left: %v", left)
	}
}

func TestEmergencyEnds(t *testing.T) {
	for name, change := range map[string]func(e *emEnv){
		"time is up":      func(e *emEnv) { e.ask(time.Now(), "") },
		"server stopped":  func(e *emEnv) { e.write("servers/work/trapdoor.stopped", "") },
		"server removed":  func(e *emEnv) { _ = os.RemoveAll(e.root + "/servers/work") },
		"container stops": func(e *emEnv) { e.Stop(context.Background()) },
	} {
		t.Run(name, func(t *testing.T) {
			e := newEmEnv(t)
			e.ask(time.Now().Add(time.Hour), "")
			e.Sync(t.Context())
			e.restart() // also what another process started
			change(e)
			if name != "container stops" {
				e.Sync(t.Context())
			}
			e.gone()
		})
	}
}

func TestEmergencyClock(t *testing.T) {
	e := newEmEnv(t)
	sum := e.ask(time.Now().Add(time.Hour), "2019-12-30 23:00:00")
	e.Sync(t.Context())
	e.status("error " + sum + " libfaketime is not installed in the VPN container")
	e.gone()

	e.write("faketime.so", "")
	e.ask(time.Now().Add(2*time.Hour), "2019-12-30 23:00:00")
	e.Sync(t.Context())
	// timeout itself runs in today's time.
	if got := e.sys.running[1]; !strings.HasSuffix(got, " env LD_PRELOAD="+e.root+"/faketime.so FAKETIME=@2019-12-30 23:00:00 openvpn --config trapdoor-emergency/server.conf") ||
		e.sys.started != "work TZ=UTC" {
		t.Fatalf("%q, %q", got, e.sys.started)
	}
}

// What does not work is not tried for ever, and leaves nothing open.
func TestEmergencyFails(t *testing.T) {
	e := newEmEnv(t)
	e.sys.dies = true
	sum := e.ask(time.Now().Add(time.Hour), "")
	for range 10 {
		e.Sync(t.Context())
	}
	e.status("error " + sum + " OpenVPN exits right after its start; the VPN container's log says why")
	if e.sys.last != emTries {
		t.Fatalf("started %d times", e.sys.last)
	}
	e.gone()

	// Tried again when it changes.
	e.sys.dies = false
	sum = e.ask(time.Now().Add(2*time.Hour), "")
	e.Sync(t.Context())
	e.Sync(t.Context())
	e.status("ok " + sum)

	e = newEmEnv(t)
	sum = e.ask(time.Now().Add(time.Hour), "")
	e.write(emFiles+"rules", "bogus")
	e.Sync(t.Context())
	e.status("error " + sum + " iptables-restore v1.8: line 3 failed")
	e.gone()

	e = newEmEnv(t)
	e.sys.noStart = errors.New("no timeout")
	sum = e.ask(time.Now().Add(time.Hour), "")
	e.Sync(t.Context())
	e.status("error " + sum + " no timeout")
	e.gone()
}

// On the host's network a killed container leaves its device and rules.
func TestEmergencyLeftovers(t *testing.T) {
	e := newEmEnv(t)
	e.sys.devices = []Device{{Name: "tdeffffff"}, {Name: "tun0"}, {Name: "tdebug"}}
	e.sys.chains["TDE-ffffff"] = ""
	e.sys.jumps = []string{"nat PREROUTING -j TDE-ffffff"}
	e.Sync(t.Context())
	if len(e.sys.devices) != 2 || len(e.sys.jumps) != 0 || len(e.sys.chains) != 0 {
		t.Fatalf("left %v %q", e.sys.devices, e.sys.jumps)
	}
}

func TestLinuxDaemon(t *testing.T) {
	l := Linux{}
	dir := t.TempDir()
	pid, exited, err := l.Start(dir, []string{"X=made"}, "sh", "-c", `echo "$X" >it; exec sleep 30`)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Signal(pid, syscall.SIGKILL)
	within := func(what string, ok func() bool) {
		t.Helper()
		for range 100 {
			if ok() {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatal(what)
	}
	within("directory or environment not used", func() bool { b, _ := os.ReadFile(dir + "/it"); return string(b) == "made\n" })
	if _, err := os.Stat("/proc/self/cmdline"); err != nil {
		t.Skip("no /proc")
	}
	within("not running", func() bool { return l.Running(pid, "30") })
	if l.Running(pid, "31") {
		t.Fatal("another program taken for it")
	}
	l.Signal(pid, syscall.SIGTERM)
	within("still running", func() bool { return !l.Running(pid, "30") })
	if code := <-exited; code != 143 {
		t.Fatalf("exit code %d", code)
	}
}
