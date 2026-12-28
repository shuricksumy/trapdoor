package web

import (
	"cmp"
	"context"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/shuricksumy/trapdoor/internal/agent"
	"github.com/shuricksumy/trapdoor/internal/api"
	"github.com/shuricksumy/trapdoor/internal/httpx"
	"github.com/shuricksumy/trapdoor/internal/store"
)

const (
	attemptsEvery = 15 * time.Second
	// oneAttempt: a client without the right key sends its first packet
	// several times; within this time it is one attempt.
	oneAttempt = time.Minute
	// loopWindow is how far back the UI shows reconnect loops, and how long
	// a client's loop is not reported again.
	loopWindow = 24 * time.Hour
)

// attemptWatch remembers which events of each server's log are recorded.
type attemptWatch struct {
	mu      sync.Mutex
	servers map[string]*seenAttempts
	told    map[string]time.Time // "loop|blocked server/client" → when it was reported

	emergency map[string]api.Emergency // server → what was on at the last check
}

type seenAttempts struct {
	since time.Time            // recorded before the web process started
	last  map[string]time.Time // kind and address → its latest event
	old   bool                 // the agent is too old to tell
}

// Attempts is GET /api/v1/servers/{server}/attempts.
type Attempts struct {
	Failed []store.AttemptRow    `json:"failed"` // newest first
	Loops  []store.ReconnectLoop `json:"loops"`  // in the last 24 hours
	// Refused: this server's clients that are back but cannot connect.
	Refused []api.RefusedClient `json:"refused"`
	// AgentOld: the server's node runs a version that does not report them.
	AgentOld bool `json:"agent_old,omitempty"`
}

func (s *Server) registerAttemptRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/servers/{server}/attempts", s.handleAttempts)
}

func (s *Server) handleAttempts(w http.ResponseWriter, r *http.Request) {
	days := 7
	if v := r.URL.Query().Get("days"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 90 {
			httpx.WriteError(w, http.StatusBadRequest, "days must be 1 to 90")
			return
		}
		days = n
	}
	server, now := r.PathValue("server"), s.Now()
	failed, err := s.Stats.DB.FailedAttempts(r.Context(), server, now.AddDate(0, 0, -days))
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	loops, err := s.Stats.DB.ReconnectLoops(r.Context(), server, now.Add(-loopWindow))
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	out := Attempts{Failed: failed, Loops: loops, Refused: []api.RefusedClient{}}
	if certs, err := s.agent(r).ListCerts(r.Context()); err == nil { // the rest is useful without it
		out.Refused = append(out.Refused, s.refusedClients(r.Context(), server, certs)...)
	}
	s.attempts.mu.Lock()
	if st := s.attempts.servers[server]; st != nil {
		out.AgentOld = st.old
	}
	s.attempts.mu.Unlock()
	httpx.WriteJSON(w, http.StatusOK, out)
}

// WatchAttempts records the connection attempts to every OpenVPN server and
// reports clients that keep reconnecting.
func (s *Server) WatchAttempts(ctx context.Context) {
	t := time.NewTicker(attemptsEvery)
	defer t.Stop()
	for {
		s.checkAttempts(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (s *Server) checkAttempts(ctx context.Context) {
	info, err := s.Agent.Info(ctx)
	if err != nil && len(info.Servers) == 0 {
		return // the next check tries again
	}
	for _, srv := range info.Servers {
		if srv.Type != api.TypeOpenVPN || !srv.PKIReady {
			continue
		}
		if err := s.recordAttempts(ctx, srv.ID); err != nil {
			s.Log.Debug("connection attempts not read", "server", srv.ID, "err", err)
			continue
		}
		s.reportLoops(ctx, srv)
		s.reportBlocked(ctx, srv)
	}
	s.followEmergency(ctx, info.Servers)
}

func (s *Server) recordAttempts(ctx context.Context, server string) error {
	l, err := s.Agent.Server(server).ConnLog(ctx)
	w := &s.attempts
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.servers == nil {
		w.servers = map[string]*seenAttempts{}
	}
	st := w.servers[server]
	if st == nil {
		since, derr := s.Stats.DB.LastAttempt(ctx, server)
		if derr != nil {
			return derr
		}
		st = &seenAttempts{since: since}
		w.servers[server] = st
	}
	if err != nil {
		st.old = agent.IsStatus(err, http.StatusNotFound)
		return err
	}
	st.old = false
	fresh, last := newAttempts(l.Events, st)
	if err := s.Stats.DB.AddAttempts(ctx, server, fresh, s.Now()); err != nil {
		return err // not marked as seen: the next check tries again
	}
	st.last = last
	return nil
}

// newAttempts are the events that were not in the log at the last check, and
// what to remember for the next one. OpenVPN's log slides, so only what is
// still in it has to be remembered.
func newAttempts(events []api.ConnEvent, st *seenAttempts) ([]store.Attempt, map[string]time.Time) {
	var fresh []store.Attempt
	last := map[string]time.Time{}
	for _, e := range events {
		k := e.Kind + " " + e.Address
		prev, ok := last[k]
		if p, was := st.last[k]; was && (!ok || p.After(prev)) {
			prev, ok = p, true
		}
		if !e.Time.After(prev) && ok {
			last[k] = prev
			continue
		}
		last[k] = e.Time
		if !e.Time.After(st.since) {
			continue
		}
		switch e.Kind {
		case api.ConnTLS, api.ConnSource: // logged again and again
			if ok && e.Time.Sub(prev) < oneAttempt {
				continue
			}
		case api.ConnKey, api.ConnTimeout:
			if ok && e.Time.Sub(prev) < oneAttempt || refused(e, last, st.last) {
				continue
			}
		}
		ip := e.Address
		if h, _, err := net.SplitHostPort(ip); err == nil {
			ip = h
		}
		fresh = append(fresh, store.Attempt{Time: e.Time, Kind: e.Kind, Name: e.Name, IP: ip, Detail: e.Detail})
	}
	return fresh, last
}

// refused: the client's certificate was refused a moment ago. It sends its
// last packets again, which OpenVPN then logs as a wrong key.
func refused(e api.ConnEvent, seen ...map[string]time.Time) bool {
	for _, kind := range []string{api.ConnRevoked, api.ConnExpired, api.ConnCert} {
		for _, m := range seen {
			if t, ok := m[kind+" "+e.Address]; ok && e.Time.Sub(t) < oneAttempt {
				return true
			}
		}
	}
	return false
}

// tell reports whether to report k: not within a day after the last time.
func (w *attemptWatch) tell(k string, now time.Time) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if at, ok := w.told[k]; ok && now.Sub(at) < loopWindow {
		return false
	}
	if w.told == nil {
		w.told = map[string]time.Time{}
	}
	w.told[k] = now
	return true
}

// blockedTries are the names refused in the last day because they are
// revoked. A replaced certificate counts too: ask whether the client is.
func (s *Server) blockedTries(ctx context.Context, server string) (map[string]store.AttemptRow, error) {
	rows, err := s.Stats.DB.RefusedNames(ctx, server, s.Now().Add(-refusedWindow), []string{api.ConnRevoked})
	out := map[string]store.AttemptRow{}
	for _, a := range rows {
		out[a.Name] = a
	}
	return out, err
}

// reportBlocked tells the admins that a blocked client tries to connect, once
// a day per client: somebody is using a lost device.
func (s *Server) reportBlocked(ctx context.Context, srv api.ServerInfo) {
	now := s.Now()
	tries, err := s.blockedTries(ctx, srv.ID)
	if err != nil {
		return
	}
	for name, a := range tries {
		if now.Sub(a.Last) > 10*time.Minute {
			delete(tries, name)
		}
	}
	if len(tries) == 0 {
		return
	}
	certs, err := s.Agent.Server(srv.ID).ListCerts(ctx)
	if err != nil {
		return
	}
	for _, c := range certs {
		a, ok := tries[c.Name]
		if !ok || !c.Current || c.Kind == "server" || c.Status != "revoked" || !s.attempts.tell("blocked "+srv.ID+"/"+c.Name, now) {
			continue
		}
		who, from := c.Name, a.IP
		if c.Notes != "" {
			who = c.Notes + " (" + c.Name + ")"
		}
		if ip, err := netip.ParseAddr(a.IP); err == nil {
			if spot, _ := s.ipSpot(ip); spot != nil && spot.Place != "" {
				from += ", about " + spot.Place
			}
		}
		s.Log.Warn("blocked client tries to connect", "server", srv.ID, "name", c.Name, "from", a.IP)
		s.notify(ctx, func(n Notify) bool { return n.Blocked }, "Blocked "+who+" tries to connect",
			fmt.Sprintf("%s is blocked on %s and was refused at %s, from %s.\n\nThe device is switched on and still has its old profile. It cannot get in.",
				who, cmp.Or(srv.Name, srv.ID), a.Last.In(s.Location).Format("2006-01-02 15:04"), from))
	}
}

// reportLoops tells the admins about clients that keep reconnecting now, once
// a day per client.
func (s *Server) reportLoops(ctx context.Context, srv api.ServerInfo) {
	now := s.Now()
	loops, err := s.Stats.DB.ReconnectLoops(ctx, srv.ID, now.Add(-loopWindow))
	if err != nil {
		return
	}
	var names map[string]string
	for _, l := range loops {
		if now.Sub(l.Last) > 10*time.Minute {
			continue
		}
		k := srv.ID + "/" + l.Name
		if !s.attempts.tell("loop "+k, now) {
			continue
		}
		if names == nil {
			names = s.displayNames(ctx, srv.ID, srv.Type)
		}
		who, server := l.Name, cmp.Or(srv.Name, srv.ID)
		if n := names[l.Name]; n != "" {
			who = n + " (" + l.Name + ")"
		}
		s.Log.Warn("client keeps reconnecting", "server", srv.ID, "name", l.Name, "count", l.Count, "from", l.IPs)
		s.notify(ctx, func(n Notify) bool { return n.Reconnects }, who+" keeps reconnecting",
			fmt.Sprintf("%s connected to %s %d times since %s, from %s.\n\nOften the same profile is used on two devices, which push each other out: give each device its own client. Otherwise the device's connection keeps breaking.",
				who, server, l.Count, l.First.In(s.Location).Format("2006-01-02 15:04"), strings.Join(l.IPs, ", ")))
	}
}
