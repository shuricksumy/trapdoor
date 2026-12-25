package agent

import (
	"os"
	"path/filepath"
	"time"
)

// In Docker the VPN container applies what the agent writes (access rules,
// WireGuard servers, scripts, speed limits). While its loop runs it renews
// the time of a file next to server.conf every 10 s (docker/vpn-entrypoint.sh,
// alive), so a container that is down or stuck is noticed even when nobody
// changes anything.

const (
	vpnAliveFile = "trapdoor-vpn.alive"
	// vpnSilentAfter is longer than one slow step (a script gets 30 s).
	vpnSilentAfter = 2 * time.Minute
)

// vpnSilentSince is the VPN container's last sign of life when that is too
// long ago; nil when it works, when no container applies changes for this
// agent, or when the container is older than the sign of life (no file).
func (h *Host) vpnSilentSince(now time.Time) *time.Time {
	h.mu.RLock()
	cfg := h.cfg
	if h.ovpn != nil {
		cfg = *h.ovpn
	}
	h.mu.RUnlock()
	if cfg.Firewall != "file" && cfg.WireGuard != "file" {
		return nil
	}
	fi, err := os.Stat(filepath.Join(cfg.OpenVPNDir, vpnAliveFile))
	if err != nil || now.Sub(fi.ModTime()) < vpnSilentAfter {
		return nil
	}
	t := fi.ModTime().UTC()
	return &t
}
