package agent

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/shuricksumy/trapdoor/internal/config"
)

func TestVPNSilentSince(t *testing.T) {
	dir := t.TempDir()
	log := slog.New(slog.DiscardHandler)
	h := NewHost("secret", log)
	h.EnableWireGuard(config.Agent{OpenVPNDir: dir, WireGuard: "file", Firewall: "file"}, nil)
	now := time.Now()
	if got := h.vpnSilentSince(now); got != nil {
		t.Errorf("no file (an older VPN container): %v", got)
	}
	file := filepath.Join(dir, vpnAliveFile)
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		age    time.Duration
		silent bool
	}{{0, false}, {time.Minute, false}, {-time.Hour, false}, {3 * time.Minute, true}} {
		seen := now.Add(-c.age)
		if err := os.Chtimes(file, seen, seen); err != nil {
			t.Fatal(err)
		}
		got := h.vpnSilentSince(now)
		if (got != nil) != c.silent {
			t.Errorf("last seen %s ago: %v", c.age, got)
		}
		if got != nil && got.Sub(seen).Abs() > time.Second {
			t.Errorf("since %s, want %s", got, seen)
		}
	}
	// An agent that applies everything itself has no container to watch.
	h.EnableWireGuard(config.Agent{OpenVPNDir: dir, WireGuard: "direct", Firewall: "direct"}, nil)
	if got := h.vpnSilentSince(now); got != nil {
		t.Errorf("direct mode: %v", got)
	}
}

// A server's scripts file next to its state is not a server.
func TestLoadWireGuardSkipsScripts(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "wg0.scripts.json"), []byte(`{"presets":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	got, err := LoadWireGuard(context.Background(), config.Agent{WireGuard: "file", WireGuardDir: dir}, slog.New(slog.NewTextHandler(&out, nil)))
	if err != nil || len(got) != 0 {
		t.Fatalf("%v, %v", got, err)
	}
	if out.Len() != 0 {
		t.Errorf("logged: %s", out.String())
	}
}
