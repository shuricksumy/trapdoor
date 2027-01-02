package web

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/shuricksumy/trapdoor/internal/api"
)

// A CRL near its end is in the expiry notification, saying whose it is;
// a healthy one or one that cannot be read (only logged) is not.
func TestCRLExpiry(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	day := 24 * time.Hour
	s := &Server{Deps: Deps{Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: func() time.Time { return now }}}
	got := s.checkServerExpiry(context.Background(), api.ServerInfo{ID: "openvpn", Name: "Office", Type: api.TypeOpenVPN, CRLs: []api.CRLInfo{
		{Path: "crl.pem", Issuer: "Own CA", Own: true, ThisUpdate: now.Add(-3600 * day), NextUpdate: now.Add(5 * day)},
		{Path: "company.pem", Issuer: "Issuing CA", ThisUpdate: now.Add(-6 * day), NextUpdate: now.Add(12 * time.Hour)},
		{Path: "root.pem", Issuer: "Root CA", ThisUpdate: now.Add(-day), NextUpdate: now.Add(180 * day)},
		{Path: "junk.pem", Error: "not a CRL"},
	}})
	if len(got) != 2 {
		t.Fatalf("got %+v", got)
	}
	if !strings.Contains(got[0].name, "crl.pem from Own CA") || !strings.Contains(got[0].name, "could not renew") || got[0].server != "Office" {
		t.Errorf("own: %+v", got[0])
	}
	if !strings.Contains(got[1].name, "company.pem from Issuing CA") || !strings.Contains(got[1].name, "where it comes from") ||
		!got[1].notAfter.Equal(now.Add(12*time.Hour)) {
		t.Errorf("company: %+v", got[1])
	}

	// A member of a group keeps an outside CA's list by itself; trapdoor's own is the main server's.
	member := api.GroupServer{ServerInfo: api.ServerInfo{ID: "node2.openvpn", CRLs: []api.CRLInfo{
		{Path: "crl.pem", Issuer: "Own CA", Own: true, ThisUpdate: now.Add(-3600 * day), NextUpdate: now.Add(5 * day)},
		{Path: "company.pem", Issuer: "Issuing CA", ThisUpdate: now.Add(-6 * day), NextUpdate: now.Add(12 * time.Hour)},
	}}}
	got = s.checkServerExpiry(context.Background(), api.ServerInfo{ID: "openvpn", Name: "Office", Type: api.TypeOpenVPN,
		Group: &api.Group{Servers: []api.GroupServer{{ServerInfo: api.ServerInfo{ID: "openvpn"}, Main: true}, member}}})
	if len(got) != 1 || got[0].server != "Office (node2.openvpn)" || !strings.Contains(got[0].name, "company.pem") {
		t.Errorf("member: %+v", got)
	}
}
