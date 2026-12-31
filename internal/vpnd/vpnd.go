// Package vpnd is the VPN container: `trapdoor vpn` runs the VPN servers and
// everything around them. The agent describes what it wants in files next to
// each server; this process (the one with NET_ADMIN) applies them once a second
// and answers in files.
//
// docker/vpn-entrypoint.sh starts it, and starts it again when it ends. The
// servers go on meanwhile: every part keeps in /run what is in effect, and a new
// process takes that over.
package vpnd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Dirs are where the servers' files are.
type Dirs struct {
	OpenVPN   string // the first OpenVPN server's directory
	Servers   string // added OpenVPN servers, a directory each
	WireGuard string
	AmneziaWG string
}

// files returns every server's file of that name: trapdoor-<name> for OpenVPN,
// <id>.<name> for WireGuard and AmneziaWG.
func (d Dirs) files(name string) []string {
	var out []string
	for _, pattern := range []string{
		filepath.Join(d.OpenVPN, "trapdoor-"+name),
		filepath.Join(d.Servers, "*", "trapdoor-"+name),
		filepath.Join(d.WireGuard, "*."+name),
		filepath.Join(d.AmneziaWG, "*."+name),
	} {
		found, _ := filepath.Glob(pattern) // only a bad pattern is an error
		out = append(out, found...)
	}
	return out
}

// Device is a network device.
type Device struct {
	Name  string
	Index int // another one after the device was recreated
	// Ready: it is up and has its address. A new device is not at first.
	Ready bool
}

// System is what vpnd uses of the machine; tests have their own.
type System interface {
	// Devices in the order they were created.
	Devices() []Device
	// Run runs a command and returns its output, stdout and stderr together.
	Run(ctx context.Context, name string, args ...string) (string, error)
	// Script runs a shell script in its directory, with env added to the
	// environment, for 30 seconds at most.
	Script(ctx context.Context, path string, env []string) (string, error)
	// Has reports whether a command is installed.
	Has(name string) bool
}

// Linux is the real System.
type Linux struct{}

// Devices implements System.
func (Linux) Devices() []Device {
	ifs, err := net.Interfaces()
	if err != nil {
		return nil
	}
	out := make([]Device, len(ifs))
	for i, f := range ifs {
		out[i] = Device{f.Name, f.Index, f.Flags&net.FlagUp != 0 && hasAddress(f)}
	}
	return out
}

func hasAddress(f net.Interface) bool {
	addrs, _ := f.Addrs()
	for _, a := range addrs {
		if ip, ok := a.(*net.IPNet); ok && !ip.IP.IsLinkLocalUnicast() {
			return true
		}
	}
	return false
}

// maxRun is how long a command or script may take.
var maxRun = 30 * time.Second

// Run implements System.
func (Linux) Run(ctx context.Context, name string, args ...string) (string, error) {
	return run(ctx, exec.Command(name, args...))
}

// Script implements System.
func (Linux) Script(ctx context.Context, path string, env []string) (string, error) {
	cmd := exec.Command("sh", path)
	cmd.Dir = filepath.Dir(path)
	cmd.Env = append(os.Environ(), env...)
	return run(ctx, cmd)
}

func run(ctx context.Context, c *exec.Cmd) (string, error) {
	limited, cancel := context.WithTimeout(ctx, maxRun)
	defer cancel()
	cmd := exec.CommandContext(limited, c.Path, c.Args[1:]...)
	cmd.Dir, cmd.Env, cmd.Err = c.Dir, c.Env, c.Err
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = time.Second // then it is killed
	b, err := cmd.CombinedOutput()
	out := strings.TrimSpace(string(b))
	if errors.Is(err, exec.ErrWaitDelay) {
		err = nil // it ended well; something it left running has the output open
	}
	if err != nil && limited.Err() != nil && ctx.Err() == nil {
		out = strings.TrimSpace(out + "\n" + fmt.Sprintf("stopped after %s", maxRun))
	}
	return out, err
}

// Start implements Daemons.
func (Linux) Start(dir string, env []string, name string, args ...string) (int, <-chan int, error) {
	cmd := exec.Command(name, args...)
	cmd.Dir, cmd.Env = dir, append(os.Environ(), env...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr // files, not pipes: it can go on without this process
	if err := cmd.Start(); err != nil {
		return 0, nil, err
	}
	exited := make(chan int, 1)
	go func() {
		_ = cmd.Wait() // the state has it
		code := cmd.ProcessState.ExitCode()
		if ws, ok := cmd.ProcessState.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			code = 128 + int(ws.Signal()) // as a shell says it
		}
		exited <- code
	}()
	return cmd.Process.Pid, exited, nil
}

// Running implements Daemons. A process that has ended but was not waited for
// has no command line.
func (Linux) Running(pid int, arg string) bool {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
	return err == nil && slices.Contains(strings.Split(string(b), "\x00"), arg)
}

// Signal implements Daemons.
func (Linux) Signal(pid int, sig syscall.Signal) { _ = syscall.Kill(pid, sig) }

// Has implements System.
func (Linux) Has(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

var digits = regexp.MustCompile(`^[0-9]+$`)

// device finds a server's device; "tun+" is the first tun<N> there is.
func device(all []Device, iface string) (Device, bool) {
	prefix, any := strings.CutSuffix(iface, "+")
	for _, d := range all {
		if rest, ok := strings.CutPrefix(d.Name, prefix); ok && (any && digits.MatchString(rest) || !any && rest == "") {
			return d, true
		}
	}
	return Device{}, false
}

// setting reads the first line "<key>=value" of a file's content.
func setting(content []byte, key string) string {
	for line := range bytes.Lines(content) {
		if v, ok := strings.CutPrefix(string(line), key+"="); ok {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// answer writes a status file, only when it changes and never half.
func answer(path, line string) {
	if old, err := os.ReadFile(path); err == nil && strings.TrimSpace(string(old)) == line {
		return
	}
	writeFile(path, line+"\n")
}

// saveState writes what a part keeps in /run, never half.
func saveState(path string, st any) error {
	b, err := json.Marshal(st)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(path+".tmp", b, 0o600); err != nil {
		return err
	}
	return os.Rename(path+".tmp", path)
}

// writeFile writes a file for the agent, never half.
func writeFile(path, content string) {
	// The agent may have removed the server meanwhile: nobody to answer then.
	if os.WriteFile(path+".tmp", []byte(content), 0o644) == nil { //nolint:gosec // no secret in it; the agent may run as another user
		_ = os.Rename(path+".tmp", path)
	}
}

// lastLines returns the last n lines of a command's output as one line.
func lastLines(out string, n int) string {
	lines := strings.Split(strings.TrimSpace(out), "\n")
	return strings.Join(lines[max(0, len(lines)-n):], " ")
}

// Part is one kind of work: Sync brings it up to date with what the agent
// asks for, Stop takes out what would outlive the container on the host's
// network.
type Part interface {
	Sync(ctx context.Context)
	Stop(ctx context.Context)
}

// Run syncs the parts every second until ctx ends, then stops them in order.
// The parts of one group take turns; the groups do not wait for each other (a
// script may take its time).
func Run(ctx context.Context, groups ...[]Part) {
	var wg sync.WaitGroup
	for _, g := range groups {
		wg.Add(1)
		go func() {
			defer wg.Done()
			everySecond(ctx, func() {
				for _, p := range g {
					p.Sync(ctx)
				}
			})
		}()
	}
	wg.Wait()
	end := context.WithoutCancel(ctx)
	for _, g := range groups {
		for _, p := range g {
			p.Stop(end)
		}
	}
}

// everySecond calls f until ctx ends.
func everySecond(ctx context.Context, f func()) {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		f()
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
