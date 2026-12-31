package vpnd

import (
	"context"
	"encoding/json"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/shuricksumy/trapdoor/internal/firewall"
)

// Emergency runs emergency access (internal/agent/emergency.go): while
// <server dir>/trapdoor-emergency/env is there, a second OpenVPN runs next to
// the server and lets one old device in. The agent writes its server.conf and
// the iptables rules; here it gets its device, a route to the one address, the
// rules and, for an expired certificate, a clock that is set back. It ends when
// env is gone or the time in it has passed, whichever comes first, also without
// the agent, and OpenVPN itself (timeout) also without this process. Answered
// in status: "ok|error <sha256 of env> [message]".
//
// What runs is kept in a state directory, a file per tag: a new process takes
// over the OpenVPN of the one before.
type Emergency struct {
	dirs     Dirs
	sys      Daemons
	say      func(format string, args ...any)
	state    string
	faketime string // libfaketime
	swept    bool
}

// Daemons is a System that also starts programs that go on.
type Daemons interface {
	System
	// Start starts a program in dir with env added to the environment; it
	// outlives this process. Its output goes to this process's.
	Start(dir string, env []string, name string, args ...string) (pid int, err error)
	// Running reports whether pid is there and has arg in its command line.
	Running(pid int, arg string) bool
	Signal(pid int, sig syscall.Signal)
}

// NewEmergency returns an Emergency that keeps its state in the directory
// state; faketime is where libfaketime is installed.
func NewEmergency(dirs Dirs, sys Daemons, say func(format string, args ...any), state, faketime string) *Emergency {
	return &Emergency{dirs: dirs, sys: sys, say: say, state: state, faketime: faketime}
}

const (
	emDir  = "trapdoor-emergency"
	emConf = emDir + "/server.conf"
	// emTries: how often OpenVPN is started when it exits right away.
	emTries = 5
)

// emSettled: running this long, OpenVPN has started; emKill: it is killed when
// it has not ended this long after SIGTERM.
var emSettled, emKill = 2 * time.Second, 5 * time.Second

var emTag = regexp.MustCompile(`^[0-9a-f]{6}$`)

// emRun is what is known of one emergency access.
type emRun struct {
	ID     string    `json:"id"`
	Port   int       `json:"port"`
	Run    string    `json:"run"`    // checksum of env and server.conf it runs with
	Failed string    `json:"failed"` // the one that did not work: not tried again
	Rules  string    `json:"rules"`  // checksum of the rules in effect
	Stale  string    `json:"stale"`  // the stale file done last
	PID    int       `json:"pid"`
	Tries  int       `json:"tries"`
	At     time.Time `json:"at"` // when OpenVPN was started
}

// Sync starts, changes and ends what the agent asks for.
func (e *Emergency) Sync(ctx context.Context) {
	if !e.swept { // host network: left by a container that was killed
		e.swept = true
		for _, d := range e.sys.Devices() {
			if tag, ok := strings.CutPrefix(d.Name, "tde"); ok && emTag.MatchString(tag) && !exists(e.path(tag)) {
				e.clear(ctx, tag)
			}
		}
	}
	on := map[string]bool{}
	added, _ := filepath.Glob(filepath.Join(e.dirs.Servers, "*", emDir)) // only a bad pattern is an error
	for _, d := range append([]string{filepath.Join(e.dirs.OpenVPN, emDir)}, added...) {
		if tag := e.server(ctx, filepath.Dir(d)); tag != "" {
			on[tag] = true
		}
	}
	if ctx.Err() != nil {
		return // the container stops: Stop ends them
	}
	for _, tag := range e.known() {
		if !on[tag] {
			e.end(ctx, tag)
		}
	}
}

// server brings the emergency access of the server in dir up to date and
// returns its tag, or "" when it is off.
func (e *Emergency) server(ctx context.Context, dir string) string {
	d := filepath.Join(dir, emDir)
	env, err := os.ReadFile(filepath.Join(d, "env"))
	conf, err2 := os.ReadFile(filepath.Join(d, "server.conf"))
	rules, err3 := os.ReadFile(filepath.Join(d, "rules"))
	if err != nil || err2 != nil || err3 != nil || !exists(filepath.Join(dir, "server.conf")) || exists(filepath.Join(dir, "trapdoor.stopped")) {
		return ""
	}
	tag := setting(env, "TAG")
	until, _ := strconv.ParseInt(setting(env, "UNTIL"), 10, 64)
	left := until - time.Now().Unix()
	if !emTag.MatchString(tag) || left <= 0 {
		return ""
	}
	sum := firewall.Hash(string(env))
	run := firewall.Hash(string(env) + string(conf))
	st := e.read(tag)
	if st.Failed == run {
		return tag // tried again when it changes
	}
	id := setting(env, "SERVER_ID")
	fail := func(format string, a ...any) string {
		if ctx.Err() != nil {
			return tag // cut short, says nothing
		}
		msg := fmt.Sprintf(format, a...)
		// Nothing half open stays behind.
		e.kill(st.PID)
		e.clear(ctx, tag)
		_ = e.write(tag, emRun{ID: id, Port: st.Port, Failed: run})
		e.say("%s: emergency access failed: %s", id, msg)
		e.answer(d, "error "+sum+" "+msg)
		return tag
	}

	if st.Run != run {
		if st.PID != 0 {
			e.kill(st.PID) // the rules hold while it starts again
		} else {
			e.clear(ctx, tag)
		}
		st = emRun{ID: id, Run: run}
		st.Port, _ = strconv.Atoi(setting(env, "PORT"))
		if err := e.write(tag, st); err != nil { // first: it says what to take out again
			return fail("%v", err)
		}
	}
	clock := setting(env, "CLOCK")
	if clock != "" && !exists(e.faketime) {
		return fail("libfaketime is not installed in the VPN container")
	}
	if want := firewall.Hash(string(rules)); st.Rules != want {
		if out, err := e.open(ctx, tag, setting(env, "ADDRESS"), rules); err != nil {
			if out == "" {
				out = err.Error()
			}
			if st.Rules != "" && ctx.Err() == nil { // the ones before still hold, and the device may be connected
				st.Failed = run
				_ = e.write(tag, st)
				e.say("%s: emergency access not changed: %s", id, lastLines(out, 2))
				e.answer(d, "error "+sum+" "+lastLines(out, 2))
				return tag
			}
			return fail("%s", lastLines(out, 2))
		}
		st.Rules = want
		_ = e.write(tag, st)
	}
	if b, err := os.ReadFile(filepath.Join(d, "stale")); err == nil && string(b) != st.Stale {
		e.forget(ctx, string(b))
		st.Stale = string(b)
		_ = e.write(tag, st)
	}
	if ctx.Err() != nil {
		return tag
	}

	if st.PID != 0 && e.sys.Running(st.PID, emConf) {
		if time.Since(st.At) >= emSettled {
			if st.Tries != 0 {
				st.Tries = 0
				_ = e.write(tag, st)
			}
			e.answer(d, "ok "+sum)
		}
		return tag
	}
	if st.Tries >= emTries {
		return fail("OpenVPN exits right after its start; the VPN container's log says why")
	}
	args := []string{strconv.FormatInt(left, 10)}
	var vars []string
	if clock != "" { // env: timeout itself needs today's time
		vars = []string{"TZ=UTC"}
		args = append(args, "env", "LD_PRELOAD="+e.faketime, "FAKETIME=@"+clock)
	}
	pid, err := e.sys.Start(dir, vars, "timeout", append(args, "openvpn", "--config", emConf)...)
	if err != nil {
		return fail("%v", err)
	}
	st.PID, st.At = pid, time.Now()
	st.Tries++
	_ = e.write(tag, st)
	e.say("%s: emergency access on, %d min left", id, left/60)
	return tag
}

// open sets up the device, the route to the one address and the rules.
func (e *Emergency) open(ctx context.Context, tag, address string, rules []byte) (string, error) {
	addr, err := netip.ParseAddr(address)
	if err != nil {
		return "", err
	}
	dev := "tde" + tag
	if _, ok := device(e.sys.Devices(), dev); !ok {
		if out, err := e.sys.Run(ctx, "ip", "tuntap", "add", "dev", dev, "mode", "tun"); err != nil {
			return out, err
		}
	}
	// The rules first: nothing gets through the device without them.
	file := filepath.Join(e.state, tag+".rules")
	if err := os.WriteFile(file, rules, 0o600); err != nil {
		return "", err
	}
	if out, err := e.sys.Run(ctx, "iptables-restore", "--noflush", file); err != nil {
		return out, err
	}
	// The filter's jumps before the ones that send the device here.
	jumps := emJumps(tag)
	for i := len(jumps) - 1; i >= 0; i-- {
		if out, err := addJump(ctx, e.sys, jumps[i]); err != nil {
			return out, err
		}
	}
	if out, err := e.sys.Run(ctx, "ip", "link", "set", dev, "up"); err != nil {
		return out, err
	}
	return e.sys.Run(ctx, "ip", "route", "replace", netip.PrefixFrom(addr, addr.BitLen()).String(), "dev", dev)
}

func emJumps(tag string) []jump {
	c := "TDE-" + tag
	return []jump{{"nat", "PREROUTING", "", c}, {"nat", "POSTROUTING", "", c + "-S"}, {"", "INPUT", "", c + "-I"}, {"", "FORWARD", "", c + "-F"}}
}

// forget makes the kernel forget refused attempts ("ip port time" a line): a
// device that keeps its source port would stay on the server's side.
func (e *Emergency) forget(ctx context.Context, stale string) {
	for line := range strings.Lines(stale) {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		if _, err := netip.ParseAddr(f[0]); err != nil || !digits.MatchString(f[1]) {
			continue
		}
		for _, p := range []string{"udp", "tcp"} {
			_, _ = e.sys.Run(ctx, "conntrack", "-D", "-p", p, "-s", f[0], "--sport", f[1]) // an error: there was none
		}
	}
}

// kill ends an OpenVPN of ours and waits until it has.
func (e *Emergency) kill(pid int) {
	if pid == 0 || !e.sys.Running(pid, emConf) {
		return
	}
	e.sys.Signal(pid, syscall.SIGTERM)
	for end := time.Now().Add(emKill); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if !e.sys.Running(pid, emConf) {
			return
		}
	}
	e.sys.Signal(pid, syscall.SIGKILL)
}

// clear takes out the device and the rules. Best effort: they may not be there.
func (e *Emergency) clear(ctx context.Context, tag string) {
	_, _ = e.sys.Run(ctx, "ip", "link", "del", "tde"+tag)
	for _, j := range emJumps(tag) {
		dropChain(ctx, e.sys, j)
	}
}

func (e *Emergency) end(ctx context.Context, tag string) {
	st := e.read(tag)
	e.kill(st.PID)
	e.clear(ctx, tag)
	if st.Port != 0 { // a device that keeps its source port must not stay tied to the closed port
		for _, p := range []string{"udp", "tcp"} {
			_, _ = e.sys.Run(ctx, "conntrack", "-D", "-p", p, "--reply-port-src", strconv.Itoa(st.Port))
		}
	}
	if ctx.Err() != nil {
		return // cut short by the container's stop, which does it again
	}
	_ = os.Remove(filepath.Join(e.state, tag+".rules"))
	_ = os.Remove(e.path(tag))
	e.say("%s: emergency access off", st.ID)
}

// Stop ends all of them. They go on when the container starts again in time.
func (e *Emergency) Stop(ctx context.Context) {
	for _, tag := range e.known() {
		e.end(ctx, tag)
	}
}

// answer writes the status, only while it is on: the agent removes the directory.
func (e *Emergency) answer(dir, line string) {
	if exists(filepath.Join(dir, "env")) {
		answer(filepath.Join(dir, "status"), line)
	}
}

func (e *Emergency) path(tag string) string { return filepath.Join(e.state, tag+".json") }

// known are the tags there is state of.
func (e *Emergency) known() []string {
	files, _ := filepath.Glob(filepath.Join(e.state, "*.json"))
	var out []string
	for _, f := range files {
		out = append(out, strings.TrimSuffix(filepath.Base(f), ".json"))
	}
	return out
}

func (e *Emergency) read(tag string) emRun {
	var st emRun
	if b, err := os.ReadFile(e.path(tag)); err == nil {
		_ = json.Unmarshal(b, &st) // unreadable: as if new
	}
	return st
}

func (e *Emergency) write(tag string, st emRun) error {
	b, err := json.Marshal(st)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(e.state, 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(e.path(tag)+".tmp", b, 0o600); err != nil {
		return err
	}
	return os.Rename(e.path(tag)+".tmp", e.path(tag))
}
