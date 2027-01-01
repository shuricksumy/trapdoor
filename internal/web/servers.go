package web

import (
	"cmp"
	"context"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/shuricksumy/trapdoor/internal/api"
	"github.com/shuricksumy/trapdoor/internal/history"
	"github.com/shuricksumy/trapdoor/internal/httpx"
)

func (s *Server) registerServerControlRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/servers", s.handleServers)
	mux.HandleFunc("GET /api/v1/traffic", s.handleTraffic)
	mux.HandleFunc("POST /api/v1/servers/{server}/start", s.handleStartServer)
	mux.HandleFunc("POST /api/v1/servers/{server}/stop", s.handleStopServer)
	mux.HandleFunc("PUT /api/v1/servers/{server}/autostart", s.handleAutostart)
}

func (s *Server) handleStartServer(w http.ResponseWriter, r *http.Request) {
	info, err := s.agent(r).StartServer(r.Context())
	if err != nil {
		s.agentError(w, err)
		return
	}
	s.audit(r, "server.start", r.PathValue("server"))
	httpx.WriteJSON(w, http.StatusOK, info)
}

func (s *Server) handleStopServer(w http.ResponseWriter, r *http.Request) {
	info, err := s.agent(r).StopServer(r.Context())
	if err != nil {
		s.agentError(w, err)
		return
	}
	s.audit(r, "server.stop", r.PathValue("server"))
	httpx.WriteJSON(w, http.StatusOK, info)
}

func (s *Server) handleAutostart(w http.ResponseWriter, r *http.Request) {
	var req api.Autostart
	if !decodeJSON(w, r, &req) {
		return
	}
	info, err := s.agent(r).SetAutostart(r.Context(), req.Autostart)
	if err != nil {
		s.agentError(w, err)
		return
	}
	s.audit(r, "server.autostart", r.PathValue("server"))
	httpx.WriteJSON(w, http.StatusOK, info)
}

// handleServers lists every server on every machine with its numbers, for
// the Servers page: one call instead of one per server.
func (s *Server) handleServers(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	info, err := s.Agent.Info(ctx)
	if err != nil {
		s.agentError(w, err)
		return
	}
	today := midnightIn(s.Now(), s.Location).Unix()
	traffic, err := s.Stats.DB.TrafficSince(ctx, today)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	hours, err := s.Stats.DB.TrafficHours(ctx, today)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	purposes, err := s.Stats.DB.Purposes(ctx)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	out := make([]api.ServerSummary, len(info.Servers))
	var wg sync.WaitGroup
	for i, si := range info.Servers {
		out[i] = api.ServerSummary{ServerInfo: si, Purpose: purposes[si.ID], TodayIn: traffic[si.ID][0], TodayOut: traffic[si.ID][1],
			Hours: hourly(hours[si.ID], today, s.Now().Unix())}
		if si.Type == api.TypeOpenVPN {
			if loops, err := s.Stats.DB.ReconnectLoops(ctx, si.ID, s.Now().Add(-loopWindow)); err == nil {
				for _, l := range loops {
					out[i].Loops = append(out[i].Loops, l.Name)
				}
			}
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			cctx, cancel := context.WithTimeout(ctx, hostInfoTimeout)
			defer cancel()
			s.summarize(cctx, &out[i])
		}()
	}
	wg.Wait()
	httpx.WriteJSON(w, http.StatusOK, out)
}

// handleTraffic sums the traffic of every server on every node in a named
// period, for Home.
func (s *Server) handleTraffic(w http.ResponseWriter, r *http.Request) {
	from, to, err := history.Preset(cmp.Or(r.URL.Query().Get("preset"), "this_month"), s.Now(), s.Location)
	if err != nil {
		httpx.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	o, err := s.Stats.Overview(r.Context(), from, to, s.Location)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	httpx.WriteJSON(w, http.StatusOK, o)
}

// summarize fills in the client counts of one server.
func (s *Server) summarize(ctx context.Context, sum *api.ServerSummary) {
	a := s.Agent.Server(sum.ID)
	if sum.Group != nil && sum.PKIReady {
		if t, err := a.ClientTemplate(ctx); err == nil {
			sum.Group.Servers[0].Remote = firstRemote(t.Raw)
		}
	}
	usable := map[string]string{} // clients that can connect → display name
	switch sum.Type {
	case api.TypeOpenVPN:
		if sum.PKIReady {
			certs, err := a.ListCerts(ctx)
			if err != nil {
				sum.SummaryError = err.Error()
				return
			}
			sum.Refused = s.refusedClients(ctx, sum.ID, certs)
			now := s.Now()
			soon := now.Add(time.Duration(s.ExpiryWarnDays) * 24 * time.Hour)
			for _, c := range certs {
				if c.Current && c.Notes != "" {
					for i, l := range sum.Loops {
						if l == c.Name {
							sum.Loops[i] = c.Notes // shown as on every page
						}
					}
				}
				if !c.Current || c.Status != "valid" {
					continue
				}
				if c.Kind == "server" {
					if end := c.NotAfter; end.Before(now.Add(90 * 24 * time.Hour)) {
						sum.ServerCertEnd = &end
					}
					continue
				}
				if now.Before(c.NotAfter) {
					sum.Clients++
					usable[c.Name] = c.Notes
				}
				if c.NotAfter.Before(soon) {
					sum.Expiring++
				}
			}
			if sum.Group != nil { // a blocked client needs no profile
				sum.Group.OldProfiles = slices.DeleteFunc(slices.Clone(sum.Group.OldProfiles), func(n string) bool { _, ok := usable[n]; return !ok })
			}
		}
	default:
		peers, err := a.Peers(ctx)
		if err != nil {
			sum.SummaryError = err.Error()
			return
		}
		soon := s.Now().Add(time.Duration(s.ExpiryWarnDays) * 24 * time.Hour)
		for _, p := range peers {
			if p.Disabled {
				continue
			}
			sum.Clients++
			if !p.Expired {
				usable[p.Name] = p.Notes
			}
			if p.ExpiresAt != nil && p.ExpiresAt.Before(soon) {
				sum.Expiring++
			}
		}
	}
	grouped := sum.Group != nil && len(sum.Group.Servers) > 1 // others may run when the main one does not
	if grouped && !sum.PKIReady && sum.SummaryError == "" {
		sum.SummaryError = sum.MgmtError
	}
	if !grouped && (sum.Stopped || (sum.Type == api.TypeOpenVPN && !sum.PKIReady)) {
		return // nothing runs that could have sessions
	}
	if live, err := a.Sessions(ctx); err == nil {
		if grouped {
			for i := range sum.Group.Servers {
				if sum.Group.Servers[i].OpenVPNVersion != "" { // it answers
					sum.Group.Servers[i].Connected = 0
				}
			}
		}
		for _, x := range live.Sessions {
			delete(usable, x.Name)
			if !x.Emergency { // shown apart
				sum.Connected++
				if grouped {
					for i := range sum.Group.Servers {
						if gs := &sum.Group.Servers[i]; gs.ID == x.Server && gs.Connected >= 0 {
							gs.Connected++
						}
					}
				}
			}
		}
		if sum.Type == api.TypeOpenVPN || sum.Running { // else everyone is offline: the server is the problem
			sum.Down = s.downClients(ctx, sum.ID, usable)
		}
	} else if sum.SummaryError == "" {
		sum.SummaryError = err.Error()
	}
}

// hourly lays out bytes per hour from midnight to now: one value per hour,
// the current one last (a day with a clock change has 23 or 25).
func hourly(byHour map[int64]int64, midnight, now int64) []int64 {
	if now < midnight {
		return nil
	}
	out := make([]int64, (now-midnight)/3600+1)
	for h, n := range byHour {
		if i := (h - midnight) / 3600; i >= 0 && i < int64(len(out)) {
			out[i] += n
		}
	}
	return out
}

// midnightIn is the start of t's day in loc.
func midnightIn(t time.Time, loc *time.Location) time.Time {
	from, _, err := history.Preset("today", t, loc)
	if err != nil {
		y, m, d := t.In(loc).Date()
		return time.Date(y, m, d, 0, 0, 0, 0, loc)
	}
	return from
}
