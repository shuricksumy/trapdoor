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

	"github.com/shuricksumy/trapdoor/internal/agent"
	"github.com/shuricksumy/trapdoor/internal/api"
	"github.com/shuricksumy/trapdoor/internal/auth"
	"github.com/shuricksumy/trapdoor/internal/history"
	"github.com/shuricksumy/trapdoor/internal/store"
)

func TestServersOverviewAndControl(t *testing.T) {
	ctx := context.Background()
	local := httptest.NewServer(wgAgent(t, "local-secret"))
	t.Cleanup(local.Close)
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "td.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	m, err := NewMultiAgent(ctx, agent.NewClient(local.URL, "local-secret", 5*time.Second), db, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.CreateServer(ctx, api.CreateServer{Type: api.TypeWireGuard, ID: "wg0", PublicHost: "vpn.example.com"}); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"a", "b"} {
		if _, err := m.Server("wg0").AddPeer(ctx, api.NewPeer{Name: n}); err != nil {
			t.Fatal(err)
		}
	}
	disabled := true
	if _, err := m.Server("wg0").UpdatePeer(ctx, "b", api.PeerUpdate{Disabled: &disabled}); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 19, 15, 30, 0, 0, time.UTC)
	for _, hour := range []int64{now.Add(-2 * time.Hour).Unix(), now.Add(-20 * time.Hour).Unix()} { // today and yesterday
		if _, err := db.ExecContext(ctx, `INSERT INTO traffic_hourly (agent, name, hour, bytes_in, bytes_out) VALUES ('wg0', 'a', ?, 100, 200)`, hour-hour%3600); err != nil {
			t.Fatal(err)
		}
	}
	ends := now.Add(10 * 24 * time.Hour)
	if _, err := m.Server("wg0").UpdatePeer(ctx, "a", api.PeerUpdate{Settings: &api.PeerSettings{ExpiresAt: &ends}}); err != nil {
		t.Fatal(err)
	}
	var connects []store.Attempt
	for i := range 20 {
		connects = append(connects, store.Attempt{Time: now.Add(-time.Duration(i+1) * time.Minute), Kind: "connect", Name: "mac", IP: "203.0.113.4"})
	}
	if err := db.AddAttempts(ctx, "openvpn", connects, now); err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	h := New(Deps{Agent: m, Hosts: m, Backup: m, Stats: &history.Stats{DB: db}, Auth: auth.New(db, auth.Options{}),
		APIToken: "tok", Location: time.UTC, Log: log, Now: func() time.Time { return now }}).Handler()
	call := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer tok")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	list := func() map[string]api.ServerSummary {
		rec := call(http.MethodGet, "/api/v1/servers", "")
		var out []api.ServerSummary
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("servers: %d %s", rec.Code, rec.Body)
		}
		byID := map[string]api.ServerSummary{}
		for _, s := range out {
			byID[s.ID] = s
		}
		return byID
	}
	wg0 := list()["wg0"]
	if wg0.Clients != 1 || wg0.TodayIn != 100 || wg0.TodayOut != 200 || wg0.Stopped || !wg0.Autostart {
		t.Errorf("wg0 = %+v", wg0)
	}
	if len(wg0.Hours) != 16 || wg0.Hours[13] != 300 || wg0.Hours[15] != 0 || wg0.Expiring != 1 {
		t.Errorf("wg0 hours %v, expiring %d", wg0.Hours, wg0.Expiring)
	}
	if ov, ok := list()["openvpn"]; !ok || len(ov.Loops) != 1 || ov.Loops[0] != "mac" {
		t.Errorf("the OpenVPN server: %+v", ov)
	}

	if rec := call(http.MethodPost, "/api/v1/servers/wg0/stop", ""); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"stopped":true`) {
		t.Errorf("stop: %d %s", rec.Code, rec.Body)
	}
	if s := list()["wg0"]; !s.Stopped || s.Connected != 0 || s.SummaryError != "" {
		t.Errorf("stopped wg0 = %+v", s)
	}
	if rec := call(http.MethodPut, "/api/v1/servers/wg0/autostart", `{"autostart":false}`); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"autostart":false`) {
		t.Errorf("autostart: %d %s", rec.Code, rec.Body)
	}
	if rec := call(http.MethodPost, "/api/v1/servers/wg0/start", ""); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"stopped":false`) {
		t.Errorf("start: %d %s", rec.Code, rec.Body)
	}
}

// An OpenVPN server's numbers: expiring clients, its server certificate, and
// reconnect loops by display name.
func TestServersOpenVPNSummary(t *testing.T) {
	// the agent dates certificates by the real clock
	fixed := now
	now = time.Now().UTC()
	t.Cleanup(func() { now = fixed })
	e := newTestEnv(t, "tok")
	e.agent.info.Servers[0].PKIReady = true
	post := func(path, body string) {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer tok")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		e.h.ServeHTTP(rec, req)
		if rec.Code != http.StatusCreated {
			t.Fatalf("%s %s: %d %s", path, body, rec.Code, rec.Body)
		}
	}
	post("/api/v1/servers/openvpn/certs", `{"name":"server","kind":"server","validity_days":60}`)
	post("/api/v1/servers/openvpn/certs", `{"name":"tv","notes":"Living room TV","validity_days":400}`)
	post("/api/v1/servers/openvpn/certs", `{"name":"tablet","validity_days":10}`)
	var connects []store.Attempt
	for i := range 20 {
		// all in the last full hour: a loop counts within one hour
		at := now.Truncate(time.Hour).Add(-time.Hour + time.Duration(i)*time.Minute)
		connects = append(connects, store.Attempt{Time: at, Kind: "connect", Name: "tv", IP: "203.0.113.4"})
	}
	if err := e.col.DB.AddAttempts(context.Background(), "openvpn", connects, now); err != nil {
		t.Fatal(err)
	}
	var out []api.ServerSummary
	rec := e.get("/api/v1/servers", "tok")
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || len(out) != 1 {
		t.Fatalf("servers: %d %s", rec.Code, rec.Body)
	}
	s := out[0]
	if s.Clients != 2 || s.Expiring != 1 || s.ServerCertEnd == nil || len(s.Loops) != 1 || s.Loops[0] != "Living room TV" {
		t.Errorf("summary: clients %d, expiring %d, server cert %v, loops %v", s.Clients, s.Expiring, s.ServerCertEnd, s.Loops)
	}
}

func TestTrafficOverview(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "td.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	now := time.Date(2026, 11, 19, 15, 30, 0, 0, time.UTC)
	for _, x := range []struct {
		agent string
		at    time.Time
	}{{"wg0", now}, {"vps.wg0", now.AddDate(0, 0, -5)}, {"wg0", now.AddDate(0, -1, 0)}} {
		if _, err := db.ExecContext(ctx, `INSERT INTO traffic_hourly (agent, name, hour, bytes_in, bytes_out) VALUES (?, 'a', ?, 100, 200)`, x.agent, x.at.Truncate(time.Hour).Unix()); err != nil {
			t.Fatal(err)
		}
	}
	s := &Server{Deps: Deps{Stats: &history.Stats{DB: db}, Location: time.UTC, Now: func() time.Time { return now }}}
	get := func(query string) (int, history.Overview) {
		rec := httptest.NewRecorder()
		s.handleTraffic(rec, httptest.NewRequest("GET", "/api/v1/traffic"+query, nil))
		var o history.Overview
		_ = json.Unmarshal(rec.Body.Bytes(), &o)
		return rec.Code, o
	}
	if _, o := get(""); o.From != "2026-11-01" || o.Total.Download != 400 || o.Total.Upload != 200 || o.Servers["vps.wg0"].Download != 200 {
		t.Errorf("this month (the default), every node: %+v", o)
	}
	if _, o := get("?preset=today"); o.Step != "hour" || o.Total.Download != 200 || len(o.Servers) != 1 {
		t.Errorf("today: %+v", o)
	}
	if _, o := get("?preset=last_month"); o.From != "2026-10-01" || o.To != "2026-10-31" || o.Total.Upload != 100 {
		t.Errorf("last month: %+v", o)
	}
	if code, _ := get("?preset=never"); code != http.StatusBadRequest {
		t.Errorf("unknown period: %d", code)
	}
}
