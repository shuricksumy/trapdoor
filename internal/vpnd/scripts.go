package vpnd

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Scripts runs each server's scripts (see internal/agent/scripts.go):
// <base>scripts-up.sh (presets) and <base>up.sh (own) while the interface
// named in <base>scripts.env is up; <base>down.sh and <base>scripts-down.sh
// when it goes down, the files change, the server is removed or the container
// stops. Answered in <base>scripts.status: "ok <sum>", "error <sum> <message>"
// or "inactive".
//
// The stop scripts that belong to what is running are kept in a state
// directory, one per server: they are still there when the server's own are
// changed or gone, or this process was started again. A new container starts
// with an empty one (docker/vpn-entrypoint.sh).
type Scripts struct {
	dirs     Dirs
	sys      System
	say      func(format string, args ...any)
	state    string
	natIface string // VPN_NAT_IFACE; "" = the default route's
}

// NewScripts returns a Scripts that keeps its state in the directory state.
func NewScripts(dirs Dirs, sys System, say func(format string, args ...any), state, natIface string) *Scripts {
	return &Scripts{dirs: dirs, sys: sys, say: say, state: state, natIface: natIface}
}

// Files of a server's state: which files it is from, the scripts.env they ran
// with, the checksum over the files, the device's number, and the stop scripts.
const (
	stBase  = "base"
	stEnv   = "env"
	stSum   = "sum" // there while the start scripts are in effect
	stIndex = "ifindex"
)

// Run on the way down, in this order.
var stopScripts = []string{"down.sh", "scripts-down.sh"}

// Sync brings every server's scripts up to date.
func (s *Scripts) Sync(ctx context.Context) {
	files := s.dirs.files("scripts.env")
	var devices []Device
	if len(files) > 0 {
		devices = s.sys.Devices()
	}
	for _, file := range files {
		if ctx.Err() != nil {
			return
		}
		s.server(ctx, strings.TrimSuffix(file, "scripts.env"), devices)
	}
	// Servers whose scripts are gone (removed, or every script cleared): stop once.
	for _, id := range s.known() {
		base := s.read(id, stBase)
		if _, err := os.Stat(base + "scripts.env"); base == "" || !errors.Is(err, fs.ErrNotExist) {
			continue
		}
		s.stop(ctx, id)
		_ = os.RemoveAll(filepath.Join(s.state, id))
	}
}

func (s *Scripts) server(ctx context.Context, base string, devices []Device) {
	env, err := os.ReadFile(base + "scripts.env")
	id := setting(env, "SERVER_ID")
	if err != nil || id == "" || id != filepath.Base(id) || id == ".." {
		return
	}
	h := sha256.New() // as in internal/agent/scripts.go
	for _, n := range []string{"scripts-up.sh", "scripts-down.sh", "up.sh", "down.sh"} {
		b, _ := os.ReadFile(base + n)
		h.Write(b)
	}
	h.Write(env)
	sum := hex.EncodeToString(h.Sum(nil))
	status := base + "scripts.status"

	running := s.read(id, stSum)
	dev, up := device(devices, setting(env, "IFACE"))
	same := running != "" && up && s.read(id, stIndex) == strconv.Itoa(dev.Index)
	if same && running == sum {
		return
	}
	if !up {
		if running != "" {
			s.stop(ctx, id)
			s.say("%s: scripts stopped (interface down)", id)
		}
		answer(status, "inactive")
		return
	}
	if !same && !dev.Ready {
		return // still being set up: $SUBNET would be empty
	}

	s.stop(ctx, id)
	if err := s.keep(id, base, env, dev); err != nil {
		// Without the stop scripts nothing could undo the start scripts.
		answer(status, "error "+sum+" "+err.Error())
		return
	}
	failed := ""
	for _, n := range []string{"scripts-up.sh", "up.sh"} {
		if _, err := os.Stat(base + n); err != nil {
			continue
		}
		if out, err := s.run(ctx, env, base+n); err != nil {
			failed = n + ": " + lastLines(out, 3)
			break
		}
	}
	if ctx.Err() != nil {
		return // the container stops: Stop undoes it
	}
	// Also after an error: not run again before something changes.
	s.write(id, stSum, sum)
	if failed != "" {
		answer(status, "error "+sum+" "+failed)
		s.say("%s: scripts failed: %s", id, failed)
		return
	}
	answer(status, "ok "+sum)
	s.say("%s: scripts applied", id)
}

// keep saves what is needed to undo the start scripts, before they run.
func (s *Scripts) keep(id, base string, env []byte, dev Device) error {
	dir := filepath.Join(s.state, id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	content := map[string][]byte{stBase: []byte(base), stEnv: env, stIndex: []byte(strconv.Itoa(dev.Index))}
	for _, n := range stopScripts {
		if b, err := os.ReadFile(base + n); err == nil {
			content[n] = b
		}
	}
	for n, b := range content {
		if err := os.WriteFile(filepath.Join(dir, n), b, 0o600); err != nil {
			return err
		}
	}
	return nil
}

// stop runs the stop scripts kept when the start scripts ran.
func (s *Scripts) stop(ctx context.Context, id string) {
	dir := filepath.Join(s.state, id)
	env, err := os.ReadFile(filepath.Join(dir, stEnv))
	if err != nil {
		return
	}
	for _, n := range stopScripts {
		path := filepath.Join(dir, n)
		if _, err := os.Stat(path); err != nil {
			continue
		}
		if out, err := s.run(ctx, env, path); err != nil {
			s.say("%s: %s failed: %s", id, n, lastLines(out, 2))
		}
		if ctx.Err() != nil {
			return // cut short by the container's stop, which runs it again
		}
		_ = os.Remove(path)
	}
	_ = os.Remove(filepath.Join(dir, stSum))
}

// Stop runs every server's stop scripts: their rules would outlive the
// container on the host's network.
func (s *Scripts) Stop(ctx context.Context) {
	for _, id := range s.known() {
		s.stop(ctx, id)
	}
}

// run runs a script with the server's variables.
func (s *Scripts) run(ctx context.Context, env []byte, path string) (string, error) {
	iface := setting(env, "IFACE")
	subnet := ""
	if dev, ok := device(s.sys.Devices(), iface); ok {
		out, _ := s.sys.Run(ctx, "ip", "-4", "route", "show", "dev", dev.Name, "proto", "kernel", "scope", "link")
		subnet, _, _ = strings.Cut(out, " ")
	}
	nat := s.natIface
	if nat == "" {
		out, _ := s.sys.Run(ctx, "ip", "route", "show", "default")
		if f := strings.Fields(out); len(f) > 0 {
			for i := range f[:len(f)-1] {
				if f[i] == "dev" {
					nat = f[i+1]
					break
				}
			}
		}
	}
	out, err := s.sys.Script(ctx, path, []string{
		"SERVER_ID=" + setting(env, "SERVER_ID"), "TYPE=" + setting(env, "TYPE"), "IFACE=" + iface,
		"SUBNET=" + strings.TrimSpace(subnet), "NAT_IFACE=" + nat,
	})
	if err != nil && out == "" {
		out = err.Error()
	}
	return out, err
}

// known are the servers there is state of.
func (s *Scripts) known() []string {
	entries, _ := os.ReadDir(s.state)
	var ids []string
	for _, e := range entries {
		if e.IsDir() {
			ids = append(ids, e.Name())
		}
	}
	return ids
}

func (s *Scripts) read(id, name string) string {
	b, _ := os.ReadFile(filepath.Join(s.state, id, name))
	return strings.TrimSpace(string(b))
}

func (s *Scripts) write(id, name, v string) {
	_ = os.WriteFile(filepath.Join(s.state, id, name), []byte(v), 0o600)
}
