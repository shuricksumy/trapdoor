package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/shuricksumy/trapdoor/internal/api"
	"github.com/shuricksumy/trapdoor/internal/history"
	"github.com/shuricksumy/trapdoor/internal/store"
)

// A note and the always-on mark are set apart from each other, and go with
// the client.
func TestClientInfo(t *testing.T) {
	fixed := now
	now = time.Now().UTC() // the agent dates certificates by the real clock
	t.Cleanup(func() { now = fixed })
	e := newTestEnv(t, "tok")
	e.agent.info.Servers[0].PKIReady = true
	call := func(method, path, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, "/api/v1/servers/openvpn"+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer tok")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		e.h.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("%s %s %s: %d %s", method, path, body, rec.Code, rec.Body)
		}
		return rec
	}
	infos := func() map[string]store.ClientInfo {
		t.Helper()
		return decode[map[string]store.ClientInfo](t, call(http.MethodGet, "/client-info", "", http.StatusOK))
	}
	call(http.MethodPost, "/certs", `{"name":"router","notes":"Cabin router","validity_days":400}`, http.StatusCreated)
	call(http.MethodPost, "/certs", `{"name":"phone","validity_days":400}`, http.StatusCreated)

	call(http.MethodPut, "/client-info/router", `{"note":" In the attic\r\nSSH on port 22 "}`, http.StatusOK)
	got := decode[store.ClientInfo](t, call(http.MethodPut, "/client-info/router", `{"always_on":true}`, http.StatusOK))
	if got.Note != "In the attic\nSSH on port 22" || !got.AlwaysOn {
		t.Errorf("router: %+v", got)
	}
	call(http.MethodPut, "/client-info/router", `{"note":"`+strings.Repeat("x", maxNote+1)+`"}`, http.StatusBadRequest)
	call(http.MethodPut, "/client-info/a%2Fb", `{"note":"x"}`, http.StatusBadRequest)
	call(http.MethodPut, "/client-info/phone", `{"note":"x"}`, http.StatusOK)
	call(http.MethodPut, "/client-info/phone", `{"note":""}`, http.StatusOK)
	if m := infos(); len(m) != 1 {
		t.Errorf("nothing left to say about the phone: %+v", m)
	}

	down := func() []api.DownClient {
		t.Helper()
		return decode[[]api.DownClient](t, call(http.MethodGet, "/down", "", http.StatusOK))
	}
	if d := down(); len(d) != 1 || d[0].Name != "router" || d[0].Label != "Cabin router" || d[0].Since != nil {
		t.Errorf("the router is offline: %+v", d)
	}
	e.agent.sessions = []api.Session{{Name: "router"}}
	if d := down(); d == nil || len(d) != 0 {
		t.Errorf("the router is online: %+v", d)
	}

	call(http.MethodDelete, "/certs/router", "", http.StatusNoContent)
	if m := infos(); len(m) != 0 {
		t.Errorf("deleted with the client: %+v", m)
	}
}

func TestDownClients(t *testing.T) {
	e := newTestEnv(t, "tok")
	ctx, db := context.Background(), e.col.DB
	s := &Server{Deps: Deps{Stats: &history.Stats{DB: db}, Now: func() time.Time { return now }}}
	on := true
	for _, n := range []string{"router", "camera", "nas", "back-soon"} {
		if err := db.SetClientInfo(ctx, "openvpn", n, nil, &on); err != nil {
			t.Fatal(err)
		}
	}
	for i, x := range []struct {
		name string
		ago  time.Duration
	}{{"router", time.Hour}, {"camera", 48 * time.Hour}, {"back-soon", 2 * time.Minute}, {"phone", 48 * time.Hour}} {
		end := now.Add(-x.ago).Unix()
		if _, err := db.ExecContext(ctx, `INSERT INTO sessions (agent, name, client_id, real_address, connected_at, last_seen, disconnected_at)
			VALUES ('openvpn', ?, ?, '203.0.113.9:1', ?, ?, ?)`, x.name, i, end-600, end, end); err != nil {
			t.Fatal(err)
		}
	}
	var got []string
	for _, d := range s.downClients(ctx, "openvpn", map[string]string{"router": "Cabin router", "camera": "", "nas": "", "back-soon": "", "phone": ""}) {
		line := d.Name + "/" + d.Label
		if d.Since == nil {
			line += " never"
		}
		got = append(got, line)
	}
	if strings.Join(got, ",") != "nas/ never,camera/,router/Cabin router" {
		t.Errorf("down: %v", got)
	}
	if other := s.downClients(ctx, "wg0", map[string]string{"router": ""}); len(other) != 0 {
		t.Errorf("marks are per server: %v", other)
	}
}
