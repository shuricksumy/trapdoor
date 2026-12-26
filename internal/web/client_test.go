package web

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/shuricksumy/trapdoor/internal/api"
	"github.com/shuricksumy/trapdoor/internal/auth"
	"github.com/shuricksumy/trapdoor/internal/history"
	"github.com/shuricksumy/trapdoor/internal/store"
)

func TestClientHistory(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "td.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	at := func(server, kind, name, detail string, ago time.Duration) {
		t.Helper()
		if err := db.AddAttempts(ctx, server, []store.Attempt{{Time: now.Add(-ago), Kind: kind, Name: name, IP: "203.0.113.5", Detail: detail}}, now); err != nil {
			t.Fatal(err)
		}
	}
	at("openvpn", api.ConnOK, "anna", "OpenVPN 2.6.12 on ios", time.Hour)
	at("openvpn", api.ConnLost, "anna", "", 2*time.Hour)
	at("openvpn", api.ConnLogin, "anna", api.LoginMissing, 3*time.Hour)
	at("openvpn", api.ConnLogin, "anna", "", 40*24*time.Hour)
	at("openvpn", api.ConnLogin, "bob", "", time.Hour)
	at("nas.vpn", api.ConnExpired, "anna", "", time.Hour)

	h := New(Deps{Stats: &history.Stats{DB: db}, Auth: auth.New(db, auth.Options{}), APIToken: "tok", Location: time.UTC,
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: func() time.Time { return now }}).Handler()
	get := func(name string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/servers/openvpn/history/client/"+name, nil)
		req.Header.Set("Authorization", "Bearer tok")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	rec := get("anna")
	if rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	c := decode[ClientHistory](t, rec)
	if c.Device != "OpenVPN 2.6.12 on ios" || len(c.Refused) != 1 || c.Refused[0].Kind != api.ConnLogin || c.Refused[0].Count != 1 {
		t.Errorf("only this client's refused attempts, 30 days, this server: %+v", c)
	}
	if rec := get("..%2Fx"); rec.Code != http.StatusBadRequest {
		t.Errorf("a bad name: %d", rec.Code)
	}
}
