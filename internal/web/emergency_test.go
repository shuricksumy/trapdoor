package web

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/shuricksumy/trapdoor/internal/api"
	"github.com/shuricksumy/trapdoor/internal/auth"
	"github.com/shuricksumy/trapdoor/internal/history"
	"github.com/shuricksumy/trapdoor/internal/store"
)

// emAgent has emergency access; what was asked is in req.
type emAgent struct {
	logAgent
	req    api.EmergencyRequest
	active *api.Emergency
}

func (a *emAgent) Info(context.Context) (api.AgentInfo, error) {
	return api.AgentInfo{Servers: []api.ServerInfo{{ID: "openvpn", Type: api.TypeOpenVPN, PKIReady: true, Emergency: a.active}}}, nil
}
func (a *emAgent) Server(id string) AgentClient {
	return emServer{logServer{a: &a.logAgent, id: id}, a}
}

type emServer struct {
	logServer
	em *emAgent
}

func (s emServer) Emergency(context.Context) (api.EmergencyState, error) {
	return api.EmergencyState{Available: true, Active: s.em.active}, nil
}
func (s emServer) StartEmergency(_ context.Context, req api.EmergencyRequest) (api.EmergencyState, error) {
	s.em.req = req
	s.em.active = &api.Emergency{Client: req.Client, State: api.EmergencyWaiting, Until: time.Now().Add(time.Hour)}
	return api.EmergencyState{Available: true, Active: s.em.active}, nil
}
func (s emServer) EndEmergency(context.Context) error { s.em.active = nil; return nil }

func TestEmergencyAPI(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "td.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	clock := time.Date(2026, 12, 1, 12, 10, 0, 0, time.UTC)
	ag := &emAgent{}
	for i := range 3 {
		ag.events = append(ag.events, api.ConnEvent{Time: clock.Add(time.Duration(i-5) * time.Minute), Kind: api.ConnLogin, Detail: api.LoginMissing, Name: "anna", Address: "203.0.113.5:1000"})
	}
	srv := New(Deps{Agent: ag, Stats: &history.Stats{DB: db}, Auth: auth.New(db, auth.Options{}), APIToken: "tok", Location: time.UTC,
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: func() time.Time { return clock }})
	call := func(method, body string) int {
		req := httptest.NewRequest(method, "/api/v1/servers/openvpn/emergency", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer tok")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		return rec.Code
	}
	log := func() (out []string) {
		list, _, err := db.Audit(ctx, store.AuditFilter{}, 0, 100)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range list {
			out = append(out, e.Username+" "+e.Action+" "+e.Target)
		}
		return out
	}

	srv.checkAttempts(ctx)
	if code := call(http.MethodPost, `{"client":"anna","minutes":240}`); code != http.StatusOK {
		t.Fatalf("start = %d", code)
	}
	if ag.req.Address != "203.0.113.5" { // from the recorded attempts
		t.Errorf("asked the agent for %+v", ag.req)
	}
	// The device gets in, then the time is up.
	ag.active.State, ag.active.RealAddress = api.EmergencyConnected, "203.0.113.5:1000"
	srv.checkAttempts(ctx)
	srv.checkAttempts(ctx)
	ag.active = nil
	srv.checkAttempts(ctx)
	srv.checkAttempts(ctx)
	got := strings.Join(log(), "\n")
	for _, want := range []string{"emergency.start anna for 240 min", "trapdoor emergency.connected anna from 203.0.113.5", "trapdoor emergency.over anna"} {
		if strings.Count(got, want) != 1 {
			t.Errorf("audit log without one %q:\n%s", want, got)
		}
	}
	// Ended by an admin: said once.
	call(http.MethodPost, `{"client":"anna","minutes":60,"address":"203.0.113.9","allow_revoked":true}`)
	if ag.req.Address != "203.0.113.9" || !ag.req.AllowRevoked {
		t.Errorf("asked the agent for %+v", ag.req)
	}
	if code := call(http.MethodDelete, ""); code != http.StatusNoContent {
		t.Errorf("end = %d", code)
	}
	srv.checkAttempts(ctx)
	got = strings.Join(log(), "\n")
	if strings.Count(got, "emergency.end anna") != 1 || strings.Count(got, "emergency.over") != 1 || !strings.Contains(got, "revoked certificates too") {
		t.Errorf("audit log:\n%s", got)
	}
}
