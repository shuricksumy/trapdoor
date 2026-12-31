package web

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"time"

	"github.com/shuricksumy/trapdoor/internal/agent"
	"github.com/shuricksumy/trapdoor/internal/api"
	"github.com/shuricksumy/trapdoor/internal/httpx"
)

// Limits in effect: what each client gets now, sent to the agent, and the
// messages when a client reaches its limit.

// agentPrio: the agent's word for a priority ("" = normal).
func agentPrio(p string) string {
	if p == "high" || p == "low" {
		return p
	}
	return ""
}

// slower: the slowed speed never exceeds the normal one (0 = unlimited).
func slower(slow, normal int64) int64 {
	if slow == 0 || (normal > 0 && normal < slow) {
		return normal
	}
	return slow
}

// shapingFor is what the agent gets: the default speed, and every client
// whose speed differs from it.
func shapingFor(def Limit, ss ServerSettings, rows []LimitRow) api.Shaping {
	out := api.Shaping{Default: api.Speed{Down: def.Down, Up: def.Up, Prio: agentPrio(def.Priority)}, Clients: map[string]api.Speed{},
		LinkDown: ss.LinkDown, LinkUp: ss.LinkUp}
	for _, r := range rows {
		if r.Speed != out.Default {
			out.Clients[r.Name] = r.Speed
		}
	}
	return out
}

// applyLimits works out the speeds of a server's clients now and sends
// them to its agent. notify: send the 80% / 100% messages (the minute loop).
func (s *Server) applyLimits(ctx context.Context, server string, names []string, notify bool) (Limits, error) {
	s.limitsMu.Lock()
	all, err := s.loadLimits(ctx)
	if err != nil {
		s.limitsMu.Unlock()
		return Limits{}, err
	}
	sl := all[server]
	rows, err := s.evaluate(ctx, server, sl, names)
	if err != nil {
		s.limitsMu.Unlock()
		return Limits{}, err
	}
	var events []LimitRow
	var alarms []alarmEvent
	var ss ServerSettings
	if sl != nil {
		ss = sl.Server
	}
	tr, err := s.serverTraffic(ctx, server, ss)
	if err != nil {
		s.limitsMu.Unlock()
		return Limits{}, err
	}
	if notify && sl != nil {
		changed := false
		if alarms = s.dueAlarms(sl, tr); len(alarms) > 0 {
			changed = true
		}
		for _, r := range rows {
			if r.Limit.QuotaMB <= 0 {
				continue
			}
			level := 0
			switch used := r.Used; {
			case used >= r.Limit.QuotaMB*1_000_000:
				level = 100
			case used*10 >= r.Limit.QuotaMB*1_000_000*8:
				level = 80
			}
			if level == 0 {
				continue
			}
			c := sl.Clients[r.Name]
			if c == nil {
				c = &limitClient{}
			}
			mark := fmt.Sprintf("%d:%d", r.PeriodStart.Unix(), level)
			prev := c.Notified
			if prev == mark || (level == 80 && prev == fmt.Sprintf("%d:100", r.PeriodStart.Unix())) {
				continue
			}
			c.Notified = mark
			sl.Clients[r.Name] = c
			changed = true
			events = append(events, r)
		}
		if changed {
			if err := s.Stats.DB.SetSetting(ctx, settingLimits, all); err != nil {
				s.Log.Warn("limits: save", "err", err)
			}
		}
	}
	s.limitsMu.Unlock()

	out := Limits{Clients: rows, Server: ss, Traffic: tr}
	if sl != nil {
		out.Own = sl.Default
		out.Default = sl.Default.over(builtinLimit)
	} else {
		out.Default = builtinLimit
	}
	st, err := s.Agent.Server(server).SetShaping(ctx, shapingFor(out.Default, ss, rows))
	if err != nil {
		out.ShapingError = shapingError(err)
	} else {
		out.Shaping = &st
	}
	if len(events) > 0 {
		s.reportLimits(ctx, server, events)
	}
	if len(alarms) > 0 {
		s.reportAlarms(ctx, server, alarms)
	}
	return out, nil
}

func shapingError(err error) string {
	var ae *agent.APIError
	if errors.As(err, &ae) {
		return ae.Message
	}
	return err.Error()
}

// WatchLimits applies the limits of every server that has any, every
// minute: clients go over their usage limit, periods end, OpenVPN clients
// get new addresses when they reconnect.
func (s *Server) WatchLimits(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		s.checkLimits(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (s *Server) checkLimits(ctx context.Context) {
	all, err := s.loadLimits(ctx)
	if err != nil {
		s.Log.Warn("limits: load", "err", err)
		return
	}
	for server := range all {
		cctx, cancel := context.WithTimeout(ctx, 45*time.Second)
		if out, err := s.applyLimits(cctx, server, nil, true); err != nil {
			s.Log.Warn("limits: apply", "server", server, "err", err)
		} else if out.ShapingError != "" {
			s.Log.Warn("limits: speeds not sent", "server", server, "err", out.ShapingError)
		}
		cancel()
	}
}

// writeApplied applies the server's limits now and answers with them.
func (s *Server) writeApplied(w http.ResponseWriter, r *http.Request) {
	out, err := s.applyLimits(r.Context(), r.PathValue("server"), s.clientNames(r.Context(), s.agent(r)), false)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

// reportLimits tells the admins about clients at 80% or 100% of their limit.
func (s *Server) reportLimits(ctx context.Context, server string, rows []LimitRow) {
	names := s.serverNames(ctx, server)
	srv := names[server]
	if srv == "" {
		srv = server
	}
	loc := s.Location
	for _, r := range rows {
		who := r.Name
		if n := names[server+"/"+r.Name]; n != "" {
			who = n + " (" + r.Name + ")"
		}
		limit := fmt.Sprintf("%s per %s", formatGB(r.Limit.QuotaMB), r.Limit.Period)
		until := r.PeriodEnd.In(loc).Format("Jan 2 15:04")
		var subject, text string
		switch r.State {
		case "blocked":
			subject = who + " reached its usage limit"
			text = fmt.Sprintf("⛔ %s used %s of its %s on %s and is blocked until %s.", who, formatBytes(r.Used), limit, srv, until)
		case "slowed":
			subject = who + " reached its usage limit"
			text = fmt.Sprintf("🐢 %s used %s of its %s on %s and is slowed down to %s until %s.", who, formatBytes(r.Used), limit, srv, formatSpeed(r.Speed), until)
		default:
			subject = who + " used 80% of its usage limit"
			text = fmt.Sprintf("⚠️ %s used %s of its %s on %s (%d%%). The period ends %s.", who, formatBytes(r.Used), limit, srv,
				int(math.Floor(float64(r.Used)*100/float64(r.Limit.QuotaMB*1_000_000))), until)
		}
		s.notify(ctx, func(n Notify) bool { return n.UsageLimit }, subject, text)
	}
}
