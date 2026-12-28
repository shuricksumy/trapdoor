package web

import (
	"context"
	"fmt"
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

type logAgent struct {
	Agent
	events []api.ConnEvent
	err    error
	status string // of anna's certificate
}

func (a *logAgent) Info(context.Context) (api.AgentInfo, error) {
	return api.AgentInfo{Servers: []api.ServerInfo{{ID: "openvpn", Name: "OpenVPN", Type: api.TypeOpenVPN, PKIReady: true},
		{ID: "wg0", Type: api.TypeWireGuard, PKIReady: true}, {ID: "new", Type: api.TypeOpenVPN}}}, nil
}
func (a *logAgent) Server(id string) AgentClient { return logServer{a: a, id: id} }

type logServer struct {
	AgentClient
	a  *logAgent
	id string
}

func (s logServer) ConnLog(context.Context) (api.ConnLog, error) {
	if s.id != "openvpn" {
		panic("connlog asked of " + s.id)
	}
	return api.ConnLog{Events: s.a.events}, s.a.err
}
func (s logServer) ListCerts(context.Context) ([]api.Cert, error) {
	return []api.Cert{{Name: "anna", Notes: "Anna's phone", Current: true, Status: s.a.status}}, nil
}

func TestAttempts(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "td.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	clock := time.Date(2026, 12, 1, 12, 10, 0, 0, time.UTC)
	tg := &tgbox{}
	ag := &logAgent{}
	newServer := func() *Server {
		return New(Deps{Agent: ag, Stats: &history.Stats{DB: db}, Auth: auth.New(db, auth.Options{}), APIToken: "tok", Location: time.UTC,
			Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: func() time.Time { return clock }, SendTelegram: tg.send})
	}
	srv := newServer()
	if err := db.SetSetting(ctx, settingTelegram, TelegramSettings{Enabled: true, Token: tgToken, Chats: []string{"1"}, Notify: Notify{Reconnects: true, Blocked: true}}); err != nil {
		t.Fatal(err)
	}
	get := func(q string) Attempts {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/servers/openvpn/attempts"+q, nil)
		req.Header.Set("Authorization", "Bearer tok")
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", q, rec.Code, rec.Body)
		}
		return decode[Attempts](t, rec)
	}
	ev := func(sec int, kind, name, addr string) api.ConnEvent {
		return api.ConnEvent{Time: clock.Truncate(time.Hour).Add(time.Duration(sec) * time.Second), Kind: kind, Name: name, Address: addr}
	}

	ag.events = []api.ConnEvent{
		ev(0, "login", "anna", "203.0.113.5:1000"), ev(5, "login", "anna", "203.0.113.5:1001"),
		ev(10, "key", "", "198.51.100.9:7"), ev(12, "key", "", "198.51.100.9:7"), ev(14, "key", "", "198.51.100.9:7"), // one attempt
		ev(20, "revoked", "bob", "203.0.113.6:1"), ev(22, "key", "", "203.0.113.6:1"), // its packets again
		ev(23, "tls", "", "198.51.100.10:8"), ev(25, "tls", "", "198.51.100.10:8"), // one handshake, logged again
		ev(26, "source", "bob", "203.0.113.6:2"), ev(26, "source", "bob", "203.0.113.6:2"), ev(27, "source", "bob", "203.0.113.6:2"),
		ev(28, "lost", "bob", "203.0.113.6:2"), // not a failed attempt
	}
	srv.checkAttempts(ctx)
	srv.checkAttempts(ctx) // the same lines again
	want := "source bob 203.0.113.6 1; tls  198.51.100.10 1; revoked bob 203.0.113.6 1; key  198.51.100.9 1; login anna 203.0.113.5 2; "
	show := func(a Attempts) (s string) {
		for _, f := range a.Failed {
			s += fmt.Sprintf("%s %s %s %d; ", f.Kind, f.Name, f.IP, f.Count)
		}
		return s
	}
	if got := show(get("")); got != want {
		t.Fatalf("attempts\n got %s\nwant %s", got, want)
	}

	// The log slides on: only the new line counts. So it does after a restart
	// of the web process.
	ag.events = append(ag.events[2:], ev(30, "login", "anna", "203.0.113.5:1002"))
	srv.checkAttempts(ctx)
	srv = newServer()
	srv.checkAttempts(ctx)
	if got := show(get("?days=1")); !strings.HasPrefix(got, "login anna 203.0.113.5 3; ") {
		t.Fatalf("after sliding: %s", got)
	}
	// anna is back but cannot connect; bob has no certificate here.
	if r := get("?days=1").Refused; len(r) != 1 || r[0].Name != "anna" || r[0].Label != "Anna's phone" || r[0].Kind != "login" || r[0].Count != 3 || r[0].IP != "203.0.113.5" {
		t.Fatalf("refused = %+v", r)
	}
	if len(tg.sent) != 0 {
		t.Fatalf("message without a loop: %q", tg.sent)
	}

	// 25 connections from two addresses in a few minutes
	for i := range 25 {
		ag.events = append(ag.events, ev(60+i*10, "connect", "anna", fmt.Sprintf("203.0.113.%d:%d", 5+i%2, 2000+i)))
	}
	srv.checkAttempts(ctx)
	srv.checkAttempts(ctx)
	srv.mailWG.Wait()
	a := get("")
	if len(a.Loops) != 1 || a.Loops[0].Name != "anna" || a.Loops[0].Count != 25 || len(a.Loops[0].IPs) != 2 {
		t.Fatalf("loops = %+v", a.Loops)
	}
	if len(a.Refused) != 0 {
		t.Errorf("refused after connecting: %+v", a.Refused)
	}
	if strings.Contains(show(a), "connect") {
		t.Errorf("connections listed as failed: %s", show(a))
	}
	msgs := tg.take()
	if len(msgs) != 1 || !strings.Contains(msgs[0], "Anna's phone (anna) keeps reconnecting") || !strings.Contains(msgs[0], "connected to OpenVPN 25 times") {
		t.Fatalf("messages = %q", msgs)
	}

	// Her replaced certificate is refused: nothing to say. Then she is
	// blocked and her device tries: one message a day.
	ag.events = append(ag.events, ev(320, "revoked", "anna", "203.0.113.5:3000"))
	srv.checkAttempts(ctx)
	srv.mailWG.Wait()
	if msgs := tg.take(); len(msgs) != 0 {
		t.Fatalf("a replaced certificate: %q", msgs)
	}
	ag.status = "revoked"
	srv.checkAttempts(ctx)
	ag.events = append(ag.events, ev(340, "revoked", "anna", "203.0.113.5:3001"))
	srv.checkAttempts(ctx)
	srv.mailWG.Wait()
	if msgs := tg.take(); len(msgs) != 1 || !strings.Contains(msgs[0], "Blocked Anna's phone (anna) tries to connect") || !strings.Contains(msgs[0], "from 203.0.113.5") {
		t.Fatalf("blocked: %q", msgs)
	}

	// An agent from before this version, and one that does not answer.
	ag.err = &agent.APIError{Status: http.StatusNotFound}
	srv.checkAttempts(ctx)
	if !get("").AgentOld {
		t.Error("old agent not reported")
	}
	ag.err = fmt.Errorf("no answer")
	srv.checkAttempts(ctx)
	if get("").AgentOld {
		t.Error("unreachable agent reported as old")
	}

	clock = clock.Add(25 * time.Hour)
	if a := get("?days=1"); len(a.Loops) != 0 || len(a.Failed) != 0 {
		t.Errorf("a day later: %+v", a)
	}
}

func TestAttemptsLimits(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "td.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	list := []store.Attempt{{Time: now.Add(-100 * 24 * time.Hour), Kind: "login", Name: "old", IP: "203.0.113.1"},
		{Time: now.Add(-time.Hour), Kind: "connect", Name: "anna", IP: "203.0.113.1"}}
	for i := range 5100 { // a scan from many addresses
		list = append(list, store.Attempt{Time: now, Kind: "junk", IP: fmt.Sprintf("10.0.%d.%d", i/256, i%256)})
	}
	if err := db.AddAttempts(ctx, "openvpn", list, now); err != nil {
		t.Fatal(err)
	}
	var junk, other int
	if err := db.QueryRowContext(ctx, `SELECT SUM(kind = 'junk'), SUM(kind != 'junk') FROM attempts`).Scan(&junk, &other); err != nil {
		t.Fatal(err)
	}
	if junk != 5000 || other != 1 {
		t.Errorf("kept %d scans and %d others, want 5000 and 1", junk, other)
	}
}
