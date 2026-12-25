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
	"sync/atomic"
	"testing"
	"time"

	"github.com/shuricksumy/trapdoor/internal/auth"
	"github.com/shuricksumy/trapdoor/internal/history"
	"github.com/shuricksumy/trapdoor/internal/store"
	"github.com/shuricksumy/trapdoor/internal/version"
)

func TestReleaseNewer(t *testing.T) {
	sha := "0123456789abcdef0123456789abcdef01234567"
	r := release{Version: "0.18.0", Commit: sha, Published: time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)}
	for _, c := range []struct {
		ver, commit, date string
		want              bool
	}{
		{"0.17.1", "", "unknown", true},
		{"0.9.9", "", "unknown", true}, // by number, not by text
		{"0.18.0", "", "unknown", false},
		{"0.18.1", "", "unknown", false},
		{"1.0.0", "", "unknown", false},
		{"v0.17.1-3-gabc1234", "abc1234", "2026-12-25T13:00:00Z", true},
		{"v0.18.0-3-gabc1234-dirty", "abc1234", "2026-12-20T13:00:00Z", false},
		// Images of the main branch.
		{"latest", "fff", "2026-12-24T12:00:00+01:00", true},
		{"latest", "fff", "2026-12-26T12:00:00Z", false},
		{"latest", sha, "2026-12-25T11:00:00Z", false}, // the release's own commit
		{"latest", "fff", "unknown", false},
		{"dev", "none", "unknown", false},
	} {
		if got := r.newer(c.ver, c.commit, c.date); got != c.want {
			t.Errorf("%s (%s, %s): %v", c.ver, c.commit, c.date, got)
		}
	}
}

func TestUpdates(t *testing.T) {
	old := version.Version
	version.Version = "0.17.1"
	t.Cleanup(func() { version.Version = old })
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "td.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	var asked atomic.Int32
	answer := `{"tag_name":"v0.18.0","target_commitish":"abc","published_at":"2026-12-25T12:00:00Z","html_url":"https://evil.example.com/"}`
	status := http.StatusOK
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		if r.UserAgent() != "trapdoor" || r.URL.RawQuery != "" {
			t.Errorf("the request tells more than it should: %q %s", r.UserAgent(), r.URL)
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, answer)
	}))
	t.Cleanup(gh.Close)

	now := time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC)
	deps := Deps{Stats: &history.Stats{DB: db}, Auth: auth.New(db, auth.Options{}), APIToken: "tok", Location: time.UTC,
		UpdateCheck: true, ReleasesURL: gh.URL, Now: func() time.Time { return now }, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	call := func(s *Server, method, body string) (UpdatesInfo, int) {
		t.Helper()
		r := httptest.NewRequest(method, "/api/v1/updates", strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer tok")
		r.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, r)
		var out UpdatesInfo
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return out, rec.Code
	}
	srv := New(deps)
	if u, _ := call(srv, http.MethodGet, ""); !u.Enabled || u.Update != nil || u.Checked != nil {
		t.Fatalf("before the first check: %+v", u)
	}
	for range 3 { // once a day, however often it runs
		if err := srv.checkUpdates(ctx); err != nil {
			t.Fatal(err)
		}
	}
	u, _ := call(srv, http.MethodGet, "")
	if asked.Load() != 1 || u.Update == nil || u.Update.Version != "0.18.0" || u.Update.URL != releaseNotes+"v0.18.0" {
		t.Fatalf("asked %d times: %+v", asked.Load(), u)
	}
	// A restart does not ask again; an error the next day keeps what is known
	// and is not retried before the day after.
	srv = New(deps)
	_ = srv.checkUpdates(ctx)
	if asked.Load() != 1 {
		t.Error("asked again after a restart")
	}
	now, status = now.Add(25*time.Hour), http.StatusForbidden
	for range 2 {
		_ = srv.checkUpdates(ctx)
	}
	if u, _ := call(srv, http.MethodGet, ""); asked.Load() != 2 || u.Error == "" || u.Update == nil {
		t.Errorf("after an error: asked %d times, %+v", asked.Load(), u)
	}
	now, status, answer = now.Add(25*time.Hour), http.StatusOK, `{"tag_name":"<script>"}`
	if err := srv.checkUpdates(ctx); err == nil {
		t.Error("a strange version was accepted")
	}

	// Off: nobody is asked and nothing is shown.
	now = now.Add(48 * time.Hour)
	if u, code := call(srv, http.MethodPut, `{"enabled":false}`); code != http.StatusOK || u.Enabled || u.Update != nil {
		t.Errorf("off: %d %+v", code, u)
	}
	_ = srv.checkUpdates(ctx)
	if asked.Load() != 3 {
		t.Error("asked while it is off")
	}
	// On again: a check that is due runs at once.
	answer = `{"tag_name":"v0.17.1"}`
	if u, _ := call(srv, http.MethodPut, `{"enabled":true}`); !u.Enabled || asked.Load() != 4 || u.Latest != "0.17.1" || u.Update != nil {
		t.Errorf("on: %+v", u)
	}

	deps.UpdateCheck = false
	srv = New(deps)
	if _, code := call(srv, http.MethodPut, `{"enabled":true}`); code != http.StatusConflict {
		t.Errorf("TD_UPDATE_CHECK=off: PUT answered %d", code)
	}
	now = now.Add(48 * time.Hour)
	_ = srv.checkUpdates(ctx)
	if u, _ := call(srv, http.MethodGet, ""); u.Enabled || u.Available || asked.Load() != 4 {
		t.Errorf("TD_UPDATE_CHECK=off: %+v", u)
	}
}
