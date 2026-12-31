package vpnd

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"strings"
)

// Shaping applies the speed limits of each server: <base>shaping.sh, made by
// the agent (tc commands, see internal/shaping), is run with the server's
// device while it is up, and again when the file changes or the device was
// recreated (a restart drops its rules). Answered in <base>shaping.status:
// "ok|waiting|error <sha256> [message]". When the file is gone, the limits are
// taken out.
type Shaping struct {
	dirs    Dirs
	sys     System
	say     func(format string, args ...any)
	applied map[string]*shaped // by file
}

// shaped is what was applied from one file.
type shaped struct {
	sum string
	dev Device
	ifb string // the device uploads go through
	ok  bool   // false: apply it when the device is there
}

// NewShaping returns a Shaping with nothing applied yet.
func NewShaping(dirs Dirs, sys System, say func(format string, args ...any)) *Shaping {
	return &Shaping{dirs: dirs, sys: sys, say: say, applied: map[string]*shaped{}}
}

// Sync brings every server's limits up to date.
func (s *Shaping) Sync(ctx context.Context) {
	files := s.dirs.files("shaping.sh")
	var devices []Device
	if len(files) > 0 {
		devices = s.sys.Devices()
	}
	for _, file := range files {
		if ctx.Err() != nil {
			return
		}
		script, err := os.ReadFile(file)
		if err != nil {
			continue // removed just now: taken out below, the next time
		}
		s.apply(ctx, file, script, devices)
	}
	for file, a := range s.applied {
		if _, err := os.Stat(file); errors.Is(err, fs.ErrNotExist) {
			s.say("%s: speed limits removed", a.dev.Name)
			s.clear(ctx, a)
			delete(s.applied, file)
		}
	}
}

func (s *Shaping) apply(ctx context.Context, file string, script []byte, devices []Device) {
	hash := sha256.Sum256(script)
	sum := hex.EncodeToString(hash[:])
	status := strings.TrimSuffix(file, ".sh") + ".status"
	if !s.sys.Has("tc") { // say so instead of waiting forever
		answer(status, "error "+sum+" tc is not installed in the VPN container (iproute2-tc)")
		return
	}
	last := s.applied[file]
	dev, up := device(devices, setting(script, "# IFACE"))
	if !up {
		answer(status, "waiting "+sum)
		if last != nil {
			last.ok = false
		}
		return
	}
	if last != nil && last.ok && last.sum == sum && last.dev.Name == dev.Name && last.dev.Index == dev.Index {
		return
	}
	out, err := s.sys.Run(ctx, "sh", file, dev.Name)
	if ctx.Err() != nil {
		err = nil // stopping: not an error of the limits; taken out by Stop
	}
	// Also after an error: tried again when something changes, not every second.
	s.applied[file] = &shaped{sum: sum, dev: dev, ifb: setting(script, "IFB"), ok: true}
	if err != nil {
		if out == "" {
			out = err.Error()
		}
		answer(status, "error "+sum+" "+lastLines(out, 2))
		s.say("%s: speed limits failed: %s", dev.Name, out)
		return
	}
	answer(status, "ok "+sum)
	s.say("%s: speed limits applied", dev.Name)
}

// clear takes limits out. The device may be gone already, and its rules with it.
func (s *Shaping) clear(ctx context.Context, a *shaped) {
	_, _ = s.sys.Run(ctx, "tc", "qdisc", "del", "dev", a.dev.Name, "root")
	_, _ = s.sys.Run(ctx, "tc", "qdisc", "del", "dev", a.dev.Name, "ingress")
	if a.ifb != "" {
		_, _ = s.sys.Run(ctx, "ip", "link", "del", a.ifb)
	}
}

// Stop takes every limit out: the IFB devices would outlive the container on
// the host's network.
func (s *Shaping) Stop(ctx context.Context) {
	for file, a := range s.applied {
		s.clear(ctx, a)
		delete(s.applied, file)
	}
}
