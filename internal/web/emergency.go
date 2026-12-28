package web

import (
	"context"
	"fmt"
	"net/http"
	"net/netip"
	"time"

	"github.com/shuricksumy/trapdoor/internal/api"
	"github.com/shuricksumy/trapdoor/internal/httpx"
	"github.com/shuricksumy/trapdoor/internal/store"
)

// Devices that are back but cannot connect, and emergency access for them
// (internal/agent/emergency.go does the work).

const (
	// refusedWindow: a device that has not tried for longer is off again.
	refusedWindow = 24 * time.Hour
	// refusedMin: one refused attempt is a typo, not a device that is stuck.
	refusedMin = 2
)

// refusedKinds are the reasons with a certificate of this server's CA behind
// them, so the name is the client's. (Anyone can put a name into a
// certificate from elsewhere, api.ConnCert.)
var refusedKinds = []string{api.ConnLogin, api.ConnRevoked, api.ConnExpired, api.ConnCipher, api.ConnRejected}

func (s *Server) registerEmergencyRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/servers/{server}/emergency", s.handleEmergency)
	mux.HandleFunc("POST /api/v1/servers/{server}/emergency", s.adminOnly(s.handleStartEmergency))
	mux.HandleFunc("DELETE /api/v1/servers/{server}/emergency", s.adminOnly(s.handleEndEmergency))
}

// refusedClients are the server's clients whose latest attempts were refused.
func (s *Server) refusedClients(ctx context.Context, server string, certs []api.Cert) []api.RefusedClient {
	rows, err := s.Stats.DB.RefusedNames(ctx, server, s.Now().Add(-refusedWindow), refusedKinds)
	if err != nil {
		s.Log.Warn("refused clients", "server", server, "err", err)
		return nil
	}
	clients := map[string]api.Cert{}
	for _, c := range certs {
		if c.Current && c.Kind != "server" {
			clients[c.Name] = c
		}
	}
	var out []api.RefusedClient
	for _, a := range rows {
		c, ok := clients[a.Name]
		off := c.Status == "revoked"
		if !ok || a.Count < refusedMin && !off {
			continue
		}
		out = append(out, api.RefusedClient{Name: a.Name, Label: c.Notes, Kind: a.Kind, Detail: a.Detail, IP: a.IP,
			Count: a.Count, Last: a.Last, Revoked: off})
	}
	return out
}

func (s *Server) handleEmergency(w http.ResponseWriter, r *http.Request) {
	st, err := s.agent(r).Emergency(r.Context())
	if err != nil {
		s.agentError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, st)
}

func (s *Server) handleStartEmergency(w http.ResponseWriter, r *http.Request) {
	var req api.EmergencyRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	server := r.PathValue("server")
	if req.Address == "" {
		// OpenVPN's log is short; the last refused attempt is recorded here.
		rows, err := s.Stats.DB.RefusedNames(r.Context(), server, s.Now().Add(-refusedWindow), refusedKinds)
		if err == nil {
			for _, a := range rows {
				if a.Name == req.Client && isIPv4(a.IP) {
					req.Address = a.IP
				}
			}
		}
	}
	st, err := s.agent(r).StartEmergency(r.Context(), req)
	if err != nil {
		s.agentError(w, err)
		return
	}
	what := fmt.Sprintf("%s for %d min", req.Client, req.Minutes)
	if req.AllowRevoked {
		what += ", revoked certificates too"
	}
	s.audit(r, "emergency.start", what)
	if st.Active != nil {
		s.attempts.mu.Lock()
		s.attempts.setEmergency(server, st.Active)
		s.attempts.mu.Unlock()
	}
	httpx.WriteJSON(w, http.StatusOK, st)
}

func (s *Server) handleEndEmergency(w http.ResponseWriter, r *http.Request) {
	server := r.PathValue("server")
	st, err := s.agent(r).Emergency(r.Context())
	if err == nil {
		err = s.agent(r).EndEmergency(r.Context())
	}
	if err != nil {
		s.agentError(w, err)
		return
	}
	if st.Active != nil {
		s.audit(r, "emergency.end", st.Active.Client)
	}
	s.attempts.mu.Lock()
	s.attempts.setEmergency(server, nil)
	s.attempts.mu.Unlock()
	w.WriteHeader(http.StatusNoContent)
}

func isIPv4(s string) bool {
	a, err := netip.ParseAddr(s)
	return err == nil && a.Unmap().Is4()
}

// setEmergency remembers what is on (nil: nothing); mu is held.
func (w *attemptWatch) setEmergency(server string, e *api.Emergency) {
	if w.emergency == nil {
		w.emergency = map[string]api.Emergency{}
	}
	if e == nil {
		delete(w.emergency, server)
		return
	}
	w.emergency[server] = *e
}

// followEmergency writes into the audit log when the device got in, and when
// the access ended by itself (nobody clicked).
func (s *Server) followEmergency(ctx context.Context, servers []api.ServerInfo) {
	add := func(server, action, target string) {
		s.Log.Info("audit", "server", server, "action", action, "target", target, "by", "trapdoor")
		e := store.AuditEntry{Time: s.Now().UTC(), Username: "trapdoor", Via: "system", Action: action, Server: server, Target: target}
		if err := s.Stats.DB.AddAudit(ctx, e); err != nil {
			s.Log.Warn("audit: not stored", "err", err)
		}
	}
	s.attempts.mu.Lock()
	defer s.attempts.mu.Unlock()
	for _, srv := range servers {
		was, on := s.attempts.emergency[srv.ID]
		now := srv.Emergency
		switch {
		case now == nil && on:
			add(srv.ID, "emergency.over", was.Client)
		case now != nil && now.State == api.EmergencyConnected && on && was.State != api.EmergencyConnected && was.Client == now.Client:
			add(srv.ID, "emergency.connected", fmt.Sprintf("%s from %s", now.Client, host(now.RealAddress)))
		}
		s.attempts.setEmergency(srv.ID, now)
	}
}
