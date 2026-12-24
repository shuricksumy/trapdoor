package web

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/shuricksumy/trapdoor/internal/auth"
	"github.com/shuricksumy/trapdoor/internal/history"
	"github.com/shuricksumy/trapdoor/internal/store"
)

func TestHistoryRetention(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "td.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	day := func(d int) int64 { return now.Add(-time.Duration(d) * 24 * time.Hour).Unix() }
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	// Closed 100 and 40 days ago, one still open since 200 days, one from
	// 10 days ago; traffic hours and attempts 100 and 10 days ago.
	for i, s := range []struct {
		start int64
		end   any
	}{{day(101), day(100)}, {day(41), day(40)}, {day(200), nil}, {day(11), day(10)}} {
		exec(`INSERT INTO sessions (agent, name, client_id, real_address, connected_at, last_seen, disconnected_at)
			VALUES ('openvpn', 'alice', ?, '203.0.113.9:1', ?, ?, ?)`, i+1, s.start, s.start, s.end)
	}
	for _, d := range []int{100, 10} {
		exec(`INSERT INTO traffic_hourly (agent, name, hour, bytes_in) VALUES ('openvpn', 'alice', ?, 5)`, day(d))
		exec(`INSERT INTO attempts (server, hour, kind, name, ip, count, first_at, last_at) VALUES ('openvpn', ?, 'login', 'alice', '203.0.113.9', 1, ?, ?)`, day(d), day(d), day(d))
	}

	a := auth.New(db, auth.Options{})
	srv := New(Deps{Stats: &history.Stats{DB: db}, Auth: a, APIToken: "tok", Location: time.UTC,
		Now: func() time.Time { return now }, Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
	h := srv.Handler()
	call := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer tok")
		r.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		return rec
	}
	get := func(path string) HistoryRetention {
		t.Helper()
		rec := call(http.MethodGet, path, "")
		if rec.Code != 200 {
			t.Fatal(rec.Code, rec.Body)
		}
		var out HistoryRetention
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return out
	}

	// Default: forever, nothing deleted by the daily run.
	if g := get("/api/v1/history/retention"); g.Days != 0 || g.Older != nil || g.Oldest == nil || g.Oldest.Unix() != day(200) {
		t.Fatalf("default: %+v", g)
	}
	if n, err := srv.pruneHistory(ctx); err != nil || n != (store.HistoryCount{}) {
		t.Fatal(n, err)
	}
	// The preview for 30 days: two closed sessions, one hour, one attempt.
	if g := get("/api/v1/history/retention?days=30"); g.Older == nil || *g.Older != (store.HistoryCount{Sessions: 2, Hours: 1, Attempts: 1}) {
		t.Fatalf("preview 30: %+v", g.Older)
	}
	if g := get("/api/v1/history/retention?days=60"); g.Older == nil || g.Older.Sessions != 1 {
		t.Fatalf("preview 60: %+v", g.Older)
	}
	for _, bad := range []string{"-1", "x", "3651"} {
		if rec := call(http.MethodGet, "/api/v1/history/retention?days="+bad, ""); rec.Code != 400 {
			t.Errorf("days=%s: %d", bad, rec.Code)
		}
	}
	if rec := call(http.MethodPut, "/api/v1/history/retention", `{"days":-5}`); rec.Code != 400 {
		t.Errorf("negative days saved: %d", rec.Code)
	}

	// Saving 60 days deletes at once and is audited.
	rec := call(http.MethodPut, "/api/v1/history/retention", `{"days":60}`)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"sessions":1`) {
		t.Fatal(rec.Code, rec.Body)
	}
	var left int
	_ = db.QueryRowContext(ctx, `SELECT count(*) FROM sessions`).Scan(&left)
	if left != 3 {
		t.Errorf("sessions left: %d, want 3 (the open one stays)", left)
	}
	if g := get("/api/v1/history/retention"); g.Days != 60 || g.Older == nil || *g.Older != (store.HistoryCount{}) {
		t.Errorf("after saving: %+v %+v", g, g.Older)
	}
	entries, _, err := db.Audit(ctx, store.AuditFilter{Action: "history"}, 0, 10)
	if err != nil || len(entries) != 1 || entries[0].Target != "60 days" {
		t.Errorf("audit: %+v %v", entries, err)
	}

	// The daily run, 30 days later: the session from 40 days ago goes too.
	now = now.Add(30 * 24 * time.Hour)
	if n, err := srv.pruneHistory(ctx); err != nil || n.Sessions != 1 {
		t.Fatal(n, err)
	}
	// Forever again: nothing more goes.
	if rec := call(http.MethodPut, "/api/v1/history/retention", `{"days":0}`); rec.Code != 200 {
		t.Fatal(rec.Body)
	}
	now = now.Add(365 * 24 * time.Hour)
	if n, _ := srv.pruneHistory(ctx); n != (store.HistoryCount{}) {
		t.Errorf("deleted with forever: %+v", n)
	}
}
