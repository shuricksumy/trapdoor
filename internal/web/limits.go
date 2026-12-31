package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/shuricksumy/trapdoor/internal/api"
	"github.com/shuricksumy/trapdoor/internal/httpx"
	"github.com/shuricksumy/trapdoor/internal/store"
)

// Speed and usage limits per server (the Limits page).
//
// Each server has defaults; a client can have its own value for any of
// them. A client over its usage limit for the period (day, week from
// Monday, month; in TD_TZ) is slowed down to the "over" speed, or blocked,
// until the period ends or an admin resets it. The web part decides who is
// over (it has the traffic history) and every minute sends the agent the
// speed each client may use now (api.Shaping); the agent applies it with tc.
//
// Everything is kept in the settings table, key "limits": per server, the
// defaults and the clients with their own values or a reset.

const settingLimits = "limits"

// LimitSet holds limits; a nil field follows the server's default.
type LimitSet struct {
	Down    *int64  `json:"down"`     // kbit/s, 0 = unlimited
	Up      *int64  `json:"up"`       // kbit/s, 0 = unlimited
	QuotaMB *int64  `json:"quota_mb"` // usage limit per period in MB (1000 × 1000 bytes), 0 = none
	Period  *string `json:"period"`   // day | week | month
	// Over the usage limit: slowed down to these speeds (kbit/s), or blocked.
	SlowDown *int64 `json:"slow_down"`
	SlowUp   *int64 `json:"slow_up"`
	Block    *bool  `json:"block"`
	// Priority: high, normal or low; it needs the server's link speed.
	Priority *string `json:"priority"`
}

func (l LimitSet) empty() bool {
	return l.Down == nil && l.Up == nil && l.QuotaMB == nil && l.Period == nil && l.SlowDown == nil && l.SlowUp == nil && l.Block == nil && l.Priority == nil
}

// Limit is a LimitSet with every value filled in.
type Limit struct {
	Down     int64  `json:"down"`
	Up       int64  `json:"up"`
	QuotaMB  int64  `json:"quota_mb"`
	Period   string `json:"period"`
	SlowDown int64  `json:"slow_down"`
	SlowUp   int64  `json:"slow_up"`
	Block    bool   `json:"block"`
	Priority string `json:"priority"`
}

// builtinLimit is the default of a server nobody set limits for.
var builtinLimit = Limit{Period: "month", SlowDown: 1000, SlowUp: 1000, Priority: "normal"}

// over fills in the nil fields of s from base.
func (s LimitSet) over(base Limit) Limit {
	pick := func(p *int64, d int64) int64 {
		if p != nil {
			return *p
		}
		return d
	}
	out := Limit{Down: pick(s.Down, base.Down), Up: pick(s.Up, base.Up), QuotaMB: pick(s.QuotaMB, base.QuotaMB),
		Period: base.Period, SlowDown: pick(s.SlowDown, base.SlowDown), SlowUp: pick(s.SlowUp, base.SlowUp), Block: base.Block,
		Priority: base.Priority}
	if s.Period != nil {
		out.Period = *s.Period
	}
	if s.Block != nil {
		out.Block = *s.Block
	}
	if s.Priority != nil {
		out.Priority = *s.Priority
	}
	return out
}

const maxKbit = 10_000_000 // 10 Gbit/s

func (s LimitSet) validate() error {
	for _, v := range []struct {
		what string
		p    *int64
	}{{"speed down", s.Down}, {"speed up", s.Up}, {"slowed speed down", s.SlowDown}, {"slowed speed up", s.SlowUp}} {
		if v.p != nil && (*v.p < 0 || *v.p > maxKbit) {
			return fmt.Errorf("%s: 0 (unlimited) to %d kbit/s", v.what, maxKbit)
		}
	}
	if s.QuotaMB != nil && (*s.QuotaMB < 0 || *s.QuotaMB > 1_000_000_000) {
		return errors.New("usage limit: 0 (none) to 1,000,000,000 MB")
	}
	if s.Period != nil && *s.Period != "day" && *s.Period != "week" && *s.Period != "month" {
		return errors.New("period: day, week or month")
	}
	if s.Priority != nil && *s.Priority != "high" && *s.Priority != "normal" && *s.Priority != "low" {
		return errors.New("priority: high, normal or low")
	}
	return nil
}

type limitClient struct {
	Own LimitSet `json:"own"`
	// ResetAt: an admin reset the client's usage; what it had used in the
	// period then (ResetUsed) no longer counts.
	ResetAt   int64 `json:"reset_at,omitempty"`
	ResetUsed int64 `json:"reset_used,omitempty"`
	// Notified: the last message sent, "<period start>:<80|100>".
	Notified string `json:"notified,omitempty"`
}

type serverLimits struct {
	Default LimitSet                `json:"default"`
	Clients map[string]*limitClient `json:"clients"`
	Server  ServerSettings          `json:"server"`
	// AlarmNotified: the last alarm message per period, "<start>:<80|100>".
	AlarmNotified map[string]string `json:"alarm_notified,omitempty"`
}

// LimitRow is one client on the Limits page.
type LimitRow struct {
	Name        string     `json:"name"`
	Own         LimitSet   `json:"own"`
	Limit       Limit      `json:"limit"` // with the defaults filled in
	Used        int64      `json:"used"`  // bytes in the period (since a reset)
	PeriodStart time.Time  `json:"period_start"`
	PeriodEnd   time.Time  `json:"period_end"`
	ResetAt     *time.Time `json:"reset_at,omitempty"`
	// State: full (no speed limit), capped (its normal speed limit),
	// slowed or blocked (over its usage limit).
	State string    `json:"state"`
	Speed api.Speed `json:"speed"` // what it gets now
	// Cost this month (with prices set), and the month's traffic.
	Cost  float64     `json:"cost"`
	Month store.InOut `json:"month"`
}

// Limits is GET /api/v1/servers/{server}/limits.
type Limits struct {
	Default Limit      `json:"default"`
	Own     LimitSet   `json:"own_default"` // what was set for the server (nil = built in)
	Clients []LimitRow `json:"clients"`
	// Shaping is the agent's state of the speed rules (nil when it could
	// not be asked; ShapingError says why).
	Shaping      *api.ShapingState `json:"shaping,omitempty"`
	ShapingError string            `json:"shaping_error,omitempty"`
	Server       ServerSettings    `json:"server"`
	Traffic      ServerTraffic     `json:"traffic"`
}

func (s *Server) registerLimitRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/servers/{server}/limits", s.handleGetLimits)
	mux.HandleFunc("PUT /api/v1/servers/{server}/limits/default", s.handleSetLimitDefault)
	mux.HandleFunc("PUT /api/v1/servers/{server}/limits/clients/{name}", s.handleSetLimitClient)
	mux.HandleFunc("POST /api/v1/servers/{server}/limits/clients/{name}/reset", s.handleResetLimitClient)
	mux.HandleFunc("PUT /api/v1/servers/{server}/limits/server", s.handleSetLimitServer)
	mux.HandleFunc("GET /api/v1/servers/{server}/cost", s.handleCost)
}

func (s *Server) loadLimits(ctx context.Context) (map[string]*serverLimits, error) {
	all := map[string]*serverLimits{}
	if _, err := s.Stats.DB.Setting(ctx, settingLimits, &all); err != nil {
		return nil, err
	}
	for _, sl := range all {
		if sl.Clients == nil {
			sl.Clients = map[string]*limitClient{}
		}
	}
	return all, nil
}

// editLimits changes a server's limits under the lock and saves them.
func (s *Server) editLimits(ctx context.Context, server string, edit func(sl *serverLimits, now time.Time) error) error {
	s.limitsMu.Lock()
	defer s.limitsMu.Unlock()
	all, err := s.loadLimits(ctx)
	if err != nil {
		return err
	}
	sl := all[server]
	if sl == nil {
		sl = &serverLimits{Clients: map[string]*limitClient{}}
		all[server] = sl
	}
	if err := edit(sl, s.Now()); err != nil {
		return err
	}
	return s.Stats.DB.SetSetting(ctx, settingLimits, all)
}

// periodOf is the period containing now: [start, end) in loc.
func periodOf(period string, now time.Time, loc *time.Location) (time.Time, time.Time) {
	t := now.In(loc)
	day := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc)
	switch period {
	case "day":
		return day, day.AddDate(0, 0, 1)
	case "week":
		start := day.AddDate(0, 0, -((int(t.Weekday()) + 6) % 7)) // from Monday
		return start, start.AddDate(0, 0, 7)
	default:
		start := time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, loc)
		return start, start.AddDate(0, 1, 0)
	}
}

// evaluate works out each client's row. names: the clients to show (the
// clients of the server, those with settings and those with usage).
func (s *Server) evaluate(ctx context.Context, server string, sl *serverLimits, names []string) ([]LimitRow, error) {
	if sl == nil {
		sl = &serverLimits{Clients: map[string]*limitClient{}}
	}
	def := sl.Default.over(builtinLimit)
	now := s.Now()
	usage := map[int64]map[string]int64{} // by period start
	set := map[string]bool{}
	for _, n := range names {
		set[n] = true
	}
	for n := range sl.Clients {
		set[n] = true
	}
	rows := make([]LimitRow, 0, len(set))
	mStart, _ := periodOf("month", now, s.Location)
	monthIO, err := s.Stats.DB.UsageInOut(ctx, server, mStart.Unix())
	if err != nil {
		return nil, err
	}
	// clients with usage in the longest period count too
	for _, p := range []string{"month", "week"} {
		start, _ := periodOf(p, now, s.Location)
		u, err := s.Stats.DB.Usage(ctx, server, start.Unix())
		if err != nil {
			return nil, err
		}
		usage[start.Unix()] = u
		for n := range u {
			set[n] = true
		}
	}
	for n := range set {
		c := sl.Clients[n]
		if c == nil {
			c = &limitClient{}
		}
		lim := c.Own.over(def)
		start, end := periodOf(lim.Period, now, s.Location)
		u, ok := usage[start.Unix()]
		if !ok {
			var err error
			if u, err = s.Stats.DB.Usage(ctx, server, start.Unix()); err != nil {
				return nil, err
			}
			usage[start.Unix()] = u
		}
		row := LimitRow{Name: n, Own: c.Own, Limit: lim, Used: u[n], PeriodStart: start, PeriodEnd: end}
		if c.ResetAt >= start.Unix() && c.ResetAt > 0 {
			row.Used = max(0, row.Used-c.ResetUsed)
			at := time.Unix(c.ResetAt, 0).UTC()
			row.ResetAt = &at
		}
		row.State, row.Speed = "full", api.Speed{Down: lim.Down, Up: lim.Up}
		if lim.Down > 0 || lim.Up > 0 {
			row.State = "capped"
		}
		if lim.QuotaMB > 0 && row.Used >= lim.QuotaMB*1_000_000 {
			if lim.Block {
				row.State, row.Speed = "blocked", api.Speed{Block: true}
			} else {
				row.State, row.Speed = "slowed", api.Speed{Down: slower(lim.SlowDown, lim.Down), Up: slower(lim.SlowUp, lim.Up)}
			}
		}
		row.Speed.Prio = agentPrio(lim.Priority)
		row.Month = monthIO[n]
		row.Cost = sl.Server.cost(row.Month)
		rows = append(rows, row)
	}
	sort.Slice(rows, func(i, j int) bool { return strings.ToLower(rows[i].Name) < strings.ToLower(rows[j].Name) })
	return rows, nil
}

func (s *Server) handleGetLimits(w http.ResponseWriter, r *http.Request) {
	server := r.PathValue("server")
	c := s.agent(r)
	names := s.clientNames(r.Context(), c)
	s.limitsMu.Lock()
	all, err := s.loadLimits(r.Context())
	var rows []LimitRow
	if err == nil {
		rows, err = s.evaluate(r.Context(), server, all[server], names)
	}
	s.limitsMu.Unlock()
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	out := Limits{Default: builtinLimit, Clients: rows}
	if sl := all[server]; sl != nil {
		out.Own, out.Default, out.Server = sl.Default, sl.Default.over(builtinLimit), sl.Server
	}
	if out.Traffic, err = s.serverTraffic(r.Context(), server, out.Server); err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if st, err := c.Shaping(r.Context()); err != nil {
		out.ShapingError = shapingError(err)
	} else {
		out.Shaping = &st
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

func (s *Server) handleSetLimitDefault(w http.ResponseWriter, r *http.Request) {
	var in LimitSet
	if !decodeJSON(w, r, &in) {
		return
	}
	if err := in.validate(); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	server := r.PathValue("server")
	if err := s.editLimits(r.Context(), server, func(sl *serverLimits, _ time.Time) error {
		sl.Default = in
		return nil
	}); err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.audit(r, "limits.default", server)
	s.writeApplied(w, r)
}

func validLimitName(name string) bool {
	return name != "" && len(name) <= 128 && !strings.ContainsAny(name, "/\\\n\r\t")
}

func (s *Server) handleSetLimitClient(w http.ResponseWriter, r *http.Request) {
	var in LimitSet
	if !decodeJSON(w, r, &in) {
		return
	}
	name := r.PathValue("name")
	if !validLimitName(name) {
		httpx.WriteError(w, http.StatusBadRequest, "bad client name")
		return
	}
	if err := in.validate(); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.editLimits(r.Context(), r.PathValue("server"), func(sl *serverLimits, _ time.Time) error {
		c := sl.Clients[name]
		if c == nil {
			c = &limitClient{}
		}
		c.Own = in
		if c.Own.empty() && c.ResetAt == 0 && c.Notified == "" {
			delete(sl.Clients, name)
		} else {
			sl.Clients[name] = c
		}
		return nil
	}); err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.audit(r, "limits.client", name)
	s.writeApplied(w, r)
}

// handleResetLimitClient starts the client's usage from zero for the rest
// of the period (and gives it its speed back).
func (s *Server) handleResetLimitClient(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !validLimitName(name) {
		httpx.WriteError(w, http.StatusBadRequest, "bad client name")
		return
	}
	server := r.PathValue("server")
	if err := s.editLimits(r.Context(), server, func(sl *serverLimits, now time.Time) error {
		c := sl.Clients[name]
		if c == nil {
			c = &limitClient{}
		}
		start, _ := periodOf(c.Own.over(sl.Default.over(builtinLimit)).Period, now, s.Location)
		u, err := s.Stats.DB.Usage(r.Context(), server, start.Unix())
		if err != nil {
			return err
		}
		c.ResetAt, c.ResetUsed, c.Notified = now.Unix(), u[name], ""
		sl.Clients[name] = c
		return nil
	}); err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.audit(r, "limits.reset", name)
	s.writeApplied(w, r)
}
