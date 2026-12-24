package web

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/shuricksumy/trapdoor/internal/agent"
	"github.com/shuricksumy/trapdoor/internal/api"
	"github.com/shuricksumy/trapdoor/internal/auth"
	"github.com/shuricksumy/trapdoor/internal/history"
	"github.com/shuricksumy/trapdoor/internal/store"
)

// checkAgent is one OpenVPN or WireGuard server as the check sees it.
type checkAgent struct {
	Agent
	info     api.ServerInfo
	certs    map[string]api.Cert
	sessions []api.Session
	sn       api.ServerNetwork
	cn       map[string]api.ClientNetwork
	set      api.ServerSettings
	fw       api.FirewallPolicy
	ping     bool
	peers    []api.Peer
	wgset    api.WGSettings
	tools    []string
}

func (a *checkAgent) Server(string) AgentClient { return checkServer{a: a} }

type checkServer struct {
	AgentClient
	a *checkAgent
}

func (s checkServer) ServerInfo(context.Context) (api.ServerInfo, error) { return s.a.info, nil }
func (s checkServer) GetCert(_ context.Context, n string) (api.Cert, error) {
	if c, ok := s.a.certs[n]; ok {
		return c, nil
	}
	return api.Cert{}, &agent.APIError{Status: http.StatusNotFound}
}
func (s checkServer) ClientAuth(context.Context, string) (api.ClientAuth, error) {
	return api.ClientAuth{TOTP: true, Static: true}, nil
}
func (s checkServer) Sessions(context.Context) (api.Sessions, error) {
	return api.Sessions{Sessions: s.a.sessions}, nil
}
func (s checkServer) ServerNetwork(context.Context) (api.ServerNetwork, error) { return s.a.sn, nil }
func (s checkServer) ClientNetwork(_ context.Context, n string) (api.ClientNetwork, error) {
	return s.a.cn[n], nil
}
func (s checkServer) ServerConfig(context.Context) (api.ServerConfig, error) {
	return api.ServerConfig{Settings: s.a.set}, nil
}
func (s checkServer) NamedNetworks(context.Context) (api.NamedNetworks, error) {
	return api.NamedNetworks{Networks: []api.NamedNetwork{{Name: "Home", Networks: []string{"192.168.50.0/24"}}}}, nil
}
func (s checkServer) Firewall(context.Context) (api.Firewall, error) {
	return api.Firewall{Policy: s.a.fw, Mode: "file", Applied: true}, nil
}
func (s checkServer) RunTool(_ context.Context, tool string, req api.ToolRequest) (api.ToolResult, error) {
	s.a.tools = append(s.a.tools, tool+" "+req.Target)
	return api.ToolResult{OK: s.a.ping, Summary: "3 of 3 replies"}, nil
}
func (s checkServer) Peer(_ context.Context, n string) (api.Peer, error) {
	for _, p := range s.a.peers {
		if p.Name == n {
			return p, nil
		}
	}
	return api.Peer{}, &agent.APIError{Status: http.StatusNotFound}
}
func (s checkServer) Peers(context.Context) ([]api.Peer, error)          { return s.a.peers, nil }
func (s checkServer) WGSettings(context.Context) (api.WGSettings, error) { return s.a.wgset, nil }

func TestCheckClient(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "td.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	now := time.Date(2026, 12, 21, 20, 0, 0, 0, time.UTC)
	year := now.AddDate(1, 0, 0)
	ag := &checkAgent{
		info:  api.ServerInfo{ID: "openvpn", Type: api.TypeOpenVPN, OpenVPNVersion: "OpenVPN 2.7.10 x86_64", PKIReady: true},
		certs: map[string]api.Cert{"phone": {Name: "phone", Status: "valid", NotAfter: year}, "router": {Name: "router", Status: "valid", NotAfter: year}, "old": {Name: "old", Status: "revoked", RevokedAt: now.Add(-48 * time.Hour)}},
		sn: api.ServerNetwork{Subnet: "10.8.0.0/24", ServerIP: "10.8.0.1", Routes: []string{"192.168.111.0/24"},
			StaticIPs: map[string]string{"router": "10.8.0.222"}, ClientLANs: map[string][]string{"router": {"192.168.111.0/24"}, "phone": {"192.168.1.0/24"}}},
		cn:   map[string]api.ClientNetwork{"phone": {Routes: []string{"192.168.111.0/24"}}},
		fw:   api.FirewallPolicy{Enabled: true, Default: "allow", Rules: []api.FirewallRule{{To: "192.168.111.65", Action: "deny", Note: "lights"}}},
		ping: true,
	}
	srv := New(Deps{Agent: ag, Stats: &history.Stats{DB: db}, Auth: auth.New(db, auth.Options{}), APIToken: "tok", Location: time.UTC,
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: func() time.Time { return now }})
	check := func(name, q string) ClientCheck {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/servers/openvpn/check/"+name+q, nil)
		req.Header.Set("Authorization", "Bearer tok")
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s%s: %d %s", name, q, rec.Code, rec.Body)
		}
		return decode[ClientCheck](t, rec)
	}
	expect := func(c ClientCheck, status, answer string) {
		t.Helper()
		if c.Status != status || !strings.Contains(c.Answer, answer) {
			t.Errorf("%s %s: %s %q, want %s %q\nsteps: %+v", c.Name, c.Target, c.Status, c.Answer, status, answer, c.Steps)
		}
	}

	expect(check("old", ""), stepBad, "revoked 2 days ago")
	expect(check("nobody", ""), stepBad, "no client nobody")

	// a certificate from another CA (x509-username-field): no client in
	// trapdoor, but known from its attempts; turned away by "disable"
	if err := db.AddAttempts(ctx, "openvpn", []store.Attempt{{Time: now.Add(-3 * time.Minute), Kind: "rejected", Name: "j.doe", IP: "203.0.113.20", Detail: "disable"}}, now); err != nil {
		t.Fatal(err)
	}
	jd := check("j.doe", "")
	expect(jd, stepBad, "3 min ago from 203.0.113.20, was refused: the certificate is valid, but the server's own settings turned it away: its client file (ccd) has disable")
	if jd.Steps[0].Status != stepInfo || !strings.Contains(jd.Steps[0].Text, "not issued by trapdoor") {
		t.Errorf("first step: %+v", jd.Steps[0])
	}
	// online now, with nothing in the database
	ag.sessions = []api.Session{{Name: "smartcard", RealAddress: "203.0.113.21:4000", VirtualAddress: "10.8.0.150", ConnectedSince: now.Add(-time.Hour)}}
	expect(check("smartcard", ""), stepOK, "Nothing wrong")
	ag.sessions = nil

	// never connected, nothing reached the server
	expect(check("phone", ""), stepWarn, "never connected")
	// refused: its last attempt is the answer
	if err := db.AddAttempts(ctx, "openvpn", []store.Attempt{{Time: now.Add(-10 * time.Minute), Kind: "login", Name: "phone", IP: "203.0.113.9"}}, now); err != nil {
		t.Fatal(err)
	}
	expect(check("phone", ""), stepBad, "10 min ago from 203.0.113.9, was refused: wrong password")

	// connected, and the way to the router's LAN
	ag.sessions = []api.Session{{Name: "phone", RealAddress: "203.0.113.9:4000", VirtualAddress: "10.8.0.140", ConnectedSince: now.Add(-time.Hour)},
		{Name: "router", VirtualAddress: "10.8.0.222"}}
	c := check("phone", "?target=192.168.111.1")
	expect(c, stepOK, "Nothing wrong")
	if len(c.Steps) != 7 || !strings.Contains(c.Steps[1].Text, "OpenVPN 2.7.10 is running") || !strings.Contains(c.Steps[0].Text, "static password followed by an authenticator code") {
		t.Errorf("steps: %+v", c.Steps)
	}
	expect(check("phone", "?target=192.168.111.65"), stepBad, "Blocked by rule 1 (lights)")
	ag.ping = false
	expect(check("phone", "?target=192.168.111.1&port=80"), stepBad, "cannot open port 80")
	if got := ag.tools[len(ag.tools)-1]; got != "tcp 192.168.111.1" {
		t.Errorf("last tool: %s", got)
	}
	ag.ping = true

	// with DCO OpenVPN adds the route for an iroute itself: no route line needed
	routes := ag.sn.Routes
	ag.sn.Routes, ag.sn.DCO = nil, true
	dc := check("phone", "?target=192.168.111.1")
	expect(dc, stepOK, "Nothing wrong")
	if !slices.ContainsFunc(dc.Steps, func(s CheckStep) bool { return strings.Contains(s.Text, "OpenVPN (DCO) routes") }) {
		t.Errorf("DCO steps: %+v", dc.Steps)
	}
	ag.sn.Routes, ag.sn.DCO = routes, false

	// the gateway is offline, the server lacks its route, the client lacks one
	ag.sessions = ag.sessions[:1]
	expect(check("phone", "?target=192.168.111.1"), stepBad, "behind client router, which is not connected")
	ag.sn.Routes = nil
	expect(check("phone", "?target=192.168.111.1"), stepBad, "the server has no route")
	expect(check("phone", "?target=192.168.50.4"), stepBad, "gets no route to it")
	ag.cn["phone"] = api.ClientNetwork{Named: []api.NamedUse{{Name: "Home", As: api.NamedRoute}}}
	expect(check("phone", "?target=192.168.50.4"), stepOK, "Nothing wrong")
	expect(check("phone", "?target=192.168.1.7"), stepOK, "Nothing wrong") // its own LAN: no VPN involved
	ag.sessions = nil
	if c := check("phone", "?target=10.8.0.222"); c.Status != stepBad || !strings.Contains(c.Steps[len(c.Steps)-1].Text, "VPN address of router, which is not connected") {
		t.Errorf("VPN address of an offline client: %+v", c.Steps)
	}

	// what OpenVPN's log told about the router
	at := func(min int, kind, ip, detail string) store.Attempt {
		return store.Attempt{Time: now.Add(-time.Duration(min) * time.Minute), Kind: kind, Name: "router", IP: ip, Detail: detail}
	}
	list := []store.Attempt{at(30, "connect", "198.51.100.7", "OpenVPN 2.6.0 on linux"), at(20, "connect", "198.51.100.7", "OpenVPN 3.10.4 on ios"),
		at(5, "cipher", "198.51.100.7", "AES-128-CBC")}
	if err := db.AddAttempts(ctx, "openvpn", list, now); err != nil {
		t.Fatal(err)
	}
	expect(check("router", ""), stepBad, "no data cipher in common. Update the app on the device, or add its cipher to data-ciphers in server.conf (the device offers AES-128-CBC)")
	// OpenVPN keeps the refused client a few seconds: a short session ends after the attempt
	if _, err := db.ExecContext(ctx, `INSERT INTO sessions (agent, name, client_id, real_address, connected_at, last_seen, disconnected_at)
		VALUES ('openvpn', 'router', 1, '198.51.100.7:4000', ?1, ?1, ?2)`, now.Add(-5*time.Minute).Unix(), now.Add(-5*time.Minute+4*time.Second).Unix()); err != nil {
		t.Fatal(err)
	}
	expect(check("router", ""), stepBad, "no data cipher in common")
	list = []store.Attempt{at(4, "duplicate", "198.51.100.8", ""), at(3, "duplicate", "198.51.100.7", ""), at(2, "source", "198.51.100.7", "192.168.77.5")}
	for i := range 12 {
		list = append(list, at(100+i, "lost", "198.51.100.7", ""))
	}
	if err := db.AddAttempts(ctx, "openvpn", list, now); err != nil {
		t.Fatal(err)
	}
	ag.sessions = []api.Session{{Name: "router", RealAddress: "198.51.100.7:4000", VirtualAddress: "10.8.0.222", ConnectedSince: now.Add(-time.Minute)}}
	rc := check("router", "")
	expect(rc, stepWarn, "A second device with this client's profile connected 2 times in the last 24 hours (from 198.51.100.7, 198.51.100.8)")
	for _, want := range []string{"dropped it 12 times", "packets from 192.168.77.5", "reported OpenVPN 3.10.4 on ios"} {
		if !slices.ContainsFunc(rc.Steps, func(s CheckStep) bool { return strings.Contains(s.Text, want) }) {
			t.Errorf("no step %q: %+v", want, rc.Steps)
		}
	}
	if f, _ := db.FailedAttempts(ctx, "openvpn", now.Add(-time.Hour)); slices.ContainsFunc(f, func(a store.AttemptRow) bool { return a.Kind == "lost" || a.Kind == "connect" }) {
		t.Errorf("failed attempts: %+v", f)
	}
	ag.sessions = nil

	// bad input
	for _, q := range []string{"?target=vpn.example.com", "?target=2001:db8::1", "?port=80", "?target=10.8.0.5&port=70000"} {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/servers/openvpn/check/phone"+q, nil)
		req.Header.Set("Authorization", "Bearer tok")
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d", q, rec.Code)
		}
	}

	// WireGuard: allowed IPs decide what the device sends
	ag.info = api.ServerInfo{ID: "wg0", Type: api.TypeWireGuard}
	ag.wgset = api.WGSettings{AllowedIPs: []string{"10.9.0.0/24"}}
	ag.peers = []api.Peer{{Name: "laptop", Address: "10.9.0.2"}, {Name: "nas", Address: "10.9.0.3", LAN: []string{"192.168.5.0/24"}, Connected: true}}
	expect(check("laptop", ""), stepWarn, "No handshake yet")
	expect(check("laptop", "?target=192.168.5.10"), stepBad, "not in its allowed IPs (10.9.0.0/24)")
	ag.peers[0].AllowedIPs = []string{"10.9.0.0/24", "192.168.5.0/24"}
	ag.peers[0].Connected, ag.peers[0].LastHandshake, ag.peers[0].Endpoint = true, now.Add(-time.Minute), "198.51.100.4:51820"
	expect(check("laptop", "?target=192.168.5.10"), stepOK, "Nothing wrong")
	// its own VPN address: the server pings it through the tunnel
	own := check("laptop", "?target=10.9.0.2")
	expect(own, stepOK, "Nothing wrong")
	if !slices.ContainsFunc(own.Steps, func(s CheckStep) bool { return strings.Contains(s.Text, "this client's own VPN address") }) ||
		slices.ContainsFunc(own.Steps, func(s CheckStep) bool { return strings.Contains(s.Text, "server's own network") }) {
		t.Errorf("own address steps: %+v", own.Steps)
	}
	ag.ping = false
	expect(check("laptop", "?target=10.9.0.2"), stepWarn, "no answer to ping")
	ag.ping = true
	ag.peers[1].Connected = false
	expect(check("laptop", "?target=192.168.5.10"), stepBad, "behind client nas, which is not connected")
	ag.peers[0].Disabled = true
	expect(check("laptop", ""), stepBad, "turned off")
}
