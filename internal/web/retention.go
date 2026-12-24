package web

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/shuricksumy/trapdoor/internal/httpx"
	"github.com/shuricksumy/trapdoor/internal/store"
)

// How long the connection history (sessions with their addresses, traffic per
// client and hour, connection attempts) is kept: a setting, forever by
// default. Personal data like this may only be kept as long as it is needed
// (GDPR), so older rows are deleted once a day and when the setting changes;
// a restored backup follows it at the next start.

const settingHistoryKeep = "history.keep"

// MaxHistoryDays is the longest limit that can be set (ten years).
const MaxHistoryDays = 3650

// HistoryKeep is the setting (GET / PUT /api/v1/history/retention): Days 0 =
// forever.
type HistoryKeep struct {
	Days int `json:"days"`
}

// HistoryRetention is what GET returns: the setting, and how much a limit of
// Days (the query's days, else the setting) deletes now.
type HistoryRetention struct {
	HistoryKeep
	Older *store.HistoryCount `json:"older,omitempty"`
	// Oldest is when the recorded history starts (nil: none yet).
	Oldest *time.Time `json:"oldest,omitempty"`
}

func (s *Server) registerRetentionRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/history/retention", s.handleRetention)
	mux.HandleFunc("PUT /api/v1/history/retention", s.handleSetRetention)
}

func (s *Server) historyKeep(ctx context.Context) (HistoryKeep, error) {
	var k HistoryKeep
	_, err := s.Stats.DB.Setting(ctx, settingHistoryKeep, &k)
	return k, err
}

func (s *Server) historyCutoff(days int) time.Time {
	return s.Now().Add(-time.Duration(days) * 24 * time.Hour)
}

// WatchRetention deletes history past the limit at start and then daily.
func (s *Server) WatchRetention(ctx context.Context) {
	t := time.NewTicker(24 * time.Hour)
	defer t.Stop()
	for {
		if _, err := s.pruneHistory(ctx); err != nil {
			s.Log.Error("connection history cleanup", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (s *Server) pruneHistory(ctx context.Context) (store.HistoryCount, error) {
	k, err := s.historyKeep(ctx)
	if err != nil || k.Days == 0 {
		return store.HistoryCount{}, err
	}
	n, err := s.Stats.DB.DeleteHistory(ctx, s.historyCutoff(k.Days))
	if err == nil && n != (store.HistoryCount{}) {
		s.Log.Info("connection history older than the limit deleted", "days", k.Days,
			"sessions", n.Sessions, "traffic_hours", n.Hours, "attempts", n.Attempts)
	}
	return n, err
}

func (s *Server) handleRetention(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	k, err := s.historyKeep(ctx)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	out := HistoryRetention{HistoryKeep: k}
	days := k.Days
	if q := r.URL.Query().Get("days"); q != "" {
		if days, err = strconv.Atoi(q); err != nil || days < 0 || days > MaxHistoryDays {
			httpx.WriteError(w, http.StatusBadRequest, fmt.Sprintf("days: 0 (forever) to %d", MaxHistoryDays))
			return
		}
	}
	if days > 0 {
		n, err := s.Stats.DB.HistoryOlder(ctx, s.historyCutoff(days))
		if err != nil {
			httpx.WriteError(w, http.StatusInternalServerError, err.Error())
			return
		}
		out.Older = &n
	}
	var oldest *int64
	if err := s.Stats.DB.QueryRowContext(ctx, `SELECT min(connected_at) FROM sessions`).Scan(&oldest); err == nil && oldest != nil {
		t := time.Unix(*oldest, 0).UTC()
		out.Oldest = &t
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

func (s *Server) handleSetRetention(w http.ResponseWriter, r *http.Request) {
	var k HistoryKeep
	if !decodeJSON(w, r, &k) {
		return
	}
	if k.Days < 0 || k.Days > MaxHistoryDays {
		httpx.WriteError(w, http.StatusBadRequest, fmt.Sprintf("days: 0 (forever) to %d", MaxHistoryDays))
		return
	}
	ctx := r.Context()
	if err := s.Stats.DB.SetSetting(ctx, settingHistoryKeep, k); err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	target := "forever"
	if k.Days > 0 {
		target = fmt.Sprintf("%d days", k.Days)
	}
	s.audit(r, "history.retention", target)
	n, err := s.pruneHistory(ctx)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"days": k.Days, "deleted": n})
}
