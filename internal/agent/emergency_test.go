package agent

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/shuricksumy/trapdoor/internal/api"
	"github.com/shuricksumy/trapdoor/internal/config"
	"github.com/shuricksumy/trapdoor/internal/connlog"
	"github.com/shuricksumy/trapdoor/internal/mgmt"
	"github.com/shuricksumy/trapdoor/internal/pki"
)

// emMgmt is a management interface with a log and sessions of its own.
type emMgmt struct {
	fakeMgmt
	log      []string
	sessions []mgmt.Session
	clock    time.Time // what it believes the time is (zero = now)
}

func (f *emMgmt) at() time.Time {
	if f.clock.IsZero() {
		return time.Now()
	}
	return f.clock
}
func (f *emMgmt) Status(context.Context) (mgmt.Status, error) {
	return mgmt.Status{Time: f.at(), Sessions: f.sessions}, f.err()
}
func (f *emMgmt) Log(context.Context) ([]mgmt.LogLine, error) {
	var out []mgmt.LogLine
	for _, l := range f.log {
		out = append(out, mgmt.LogLine{Time: f.at(), Text: l})
	}
	return out, f.err()
}

type emEnv struct {
	c          *Client
	s          *Server
	dir        string
	main, away *emMgmt // the server's OpenVPN and the emergency one's
}

const emConf = `port 1194
proto udp
dev tun
topology subnet
server 10.8.0.0 255.255.255.0
ca easy-rsa/pki/ca.crt
cert easy-rsa/pki/issued/server.crt
key easy-rsa/pki/private/server.key
dh none
tls-crypt tc.key
user nobody
group nogroup
script-security 3
auth-user-pass-verify /auth.sh via-env
client-connect /connect.sh
plugin /x.so
crl-verify crl.pem
data-ciphers AES-256-GCM
push "route 192.168.1.0 255.255.255.0"
management 127.0.0.1 2080
`

func newEmEnv(t *testing.T) *emEnv {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "server.conf"), []byte(emConf), 0o644); err != nil {
		t.Fatal(err)
	}
	p, err := pki.Init(filepath.Join(dir, "easy-rsa/pki"), pki.InitOptions{}, pki.Options{})
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Agent{Token: "secret", OpenVPNDir: dir, PKIDir: filepath.Join(dir, "easy-rsa/pki"), CCDDir: filepath.Join(dir, "ccd"),
		MgmtAddr: "127.0.0.1:2080", Firewall: FirewallFile}
	s := New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), p)
	s.restartWait = 3 * time.Second
	e := &emEnv{s: s, dir: filepath.Join(dir, emDir), main: &emMgmt{}, away: &emMgmt{}}
	s.mgmt = e.main
	s.emergency().fake = e.away
	srv := httptest.NewServer(serve(s))
	t.Cleanup(srv.Close)
	e.c = NewClient(srv.URL, "secret", 20*time.Second).Server(DefaultServerID)
	for _, n := range []string{"cabin", "alice"} {
		if _, err := e.c.IssueCert(context.Background(), api.IssueCertRequest{Name: n}); err != nil {
			t.Fatal(err)
		}
	}
	return e
}

// container answers like the VPN container: "<word> <hash of env> [message]".
func (e *emEnv) container(t *testing.T, word, msg string) {
	t.Helper()
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			case <-time.After(20 * time.Millisecond):
				if env, err := os.ReadFile(filepath.Join(e.dir, "env")); err == nil {
					// In one step like the real one, or a reader may find it empty.
					_ = writeAtomic(filepath.Join(e.dir, "status"), []byte(strings.TrimSpace(word+" "+hashOf(string(env))+" "+msg)+"\n"), 0o644)
				}
			}
		}
	}()
	t.Cleanup(func() { close(stop); wg.Wait() })
}

func TestEmergency(t *testing.T) {
	e := newEmEnv(t)
	e.container(t, "ok", "")
	ctx := context.Background()
	e.main.log = []string{
		"udp4:203.0.113.7:5555 VERIFY OK: depth=0, CN=cabin",
		"udp4:203.0.113.7:5555 TLS Error: Auth Username/Password was not provided by peer",
		"udp4:203.0.113.99:1 TLS Auth Error: Auth Username/Password verification failed for peer",
		"udp4:203.0.113.99:1 SENT CONTROL [alice]: 'AUTH_FAILED' (status=1)",
	}
	st, err := e.c.StartEmergency(ctx, api.EmergencyRequest{Client: "cabin", Minutes: 60})
	if err != nil || !st.Available || st.Active == nil {
		t.Fatalf("start = %+v, %v", st, err)
	}
	a := st.Active
	if a.Client != "cabin" || a.State != api.EmergencyWaiting || a.Address != "10.8.0.254" || a.Fixed || !a.Clock.IsZero() ||
		!slices.Equal(a.From, []string{"203.0.113.7"}) || a.Until.Sub(a.Since) != time.Hour {
		t.Errorf("active = %+v", a)
	}

	conf := read(t, filepath.Join(e.dir, "server.conf"))
	for _, want := range []string{"\nca easy-rsa/pki/ca.crt\n", "\ntls-crypt tc.key\n", "\nuser nobody\n", "\nverify-x509-name cabin name\n",
		"\nproto udp\n", "\nifconfig 10.8.0.1 255.255.255.0\n", "\ncrl-verify trapdoor-emergency/crl dir\n", "\nccd-exclusive\n"} {
		if !strings.Contains(conf, want) {
			t.Errorf("config without %q:\n%s", want, conf)
		}
	}
	for _, not := range []string{"auth-user-pass", "connect.sh", "plugin", "script-security", "crl.pem", "192.168.1.0", "2080", "port 1194"} {
		if strings.Contains(conf, not) {
			t.Errorf("config has %q", not)
		}
	}
	if got := read(t, filepath.Join(e.dir, "ccd", "cabin")); got != "ifconfig-push 10.8.0.254 255.255.255.0\n" {
		t.Errorf("ccd = %q", got)
	}
	rules := read(t, filepath.Join(e.dir, "rules"))
	if !strings.Contains(rules, "-s 203.0.113.7/32 -p udp -m udp --dport 1194 -j REDIRECT --to-ports ") || strings.Contains(rules, "203.0.113.99") {
		t.Errorf("rules:\n%s", rules)
	}

	// One at a time; the same client again sets the time.
	if _, err := e.c.StartEmergency(ctx, api.EmergencyRequest{Client: "alice", Minutes: 60}); !IsStatus(err, http.StatusConflict) {
		t.Errorf("second client: %v", err)
	}
	if st, err = e.c.StartEmergency(ctx, api.EmergencyRequest{Client: "cabin", Minutes: 240}); err != nil || time.Until(st.Active.Until) < 3*time.Hour {
		t.Errorf("extend = %+v, %v", st.Active, err)
	}

	// The device connects: listed with the other sessions, marked, with real
	// times; the same start every time it is asked.
	e.away.clock = time.Date(2020, 1, 1, 0, 1, 0, 0, time.UTC)
	e.away.sessions = []mgmt.Session{{ClientID: 0, Name: "cabin", RealAddress: "udp4:203.0.113.7:5555", VirtualAddress: "10.8.0.254", ConnectedSince: e.away.clock.Add(-30 * time.Second)}}
	ss, err := e.c.Sessions(ctx)
	if err != nil || len(ss.Sessions) != 1 || !ss.Sessions[0].Emergency || ss.Sessions[0].RealAddress != "203.0.113.7:5555" {
		t.Fatalf("sessions = %+v, %v", ss, err)
	}
	since := ss.Sessions[0].ConnectedSince
	if ago := time.Since(since); ago < 0 || ago > 40*time.Second {
		t.Errorf("connected since %v", since)
	}
	e.away.clock = e.away.clock.Add(1500 * time.Millisecond)
	info, err := e.c.ServerInfo(ctx)
	if err != nil || info.Emergency == nil || info.Emergency.State != api.EmergencyConnected || !info.Emergency.ConnectedSince.Equal(since) {
		t.Errorf("info = %+v, %v", info.Emergency, err)
	}
	if err := e.c.KillSession(ctx, ss.Sessions[0].ClientID+3); err != nil { // fakeMgmt knows id 3
		t.Errorf("disconnect: %v", err)
	}

	if err := e.c.EndEmergency(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(e.dir); !os.IsNotExist(err) {
		t.Errorf("files left: %v", err)
	}
	if st, err := e.c.Emergency(ctx); err != nil || st.Active != nil {
		t.Errorf("after end = %+v, %v", st, err)
	}
}

func TestEmergencyFollowsTheDevice(t *testing.T) {
	e := newEmEnv(t)
	e.container(t, "ok", "")
	ctx := context.Background()
	if _, err := e.c.StartEmergency(ctx, api.EmergencyRequest{Client: "cabin", Minutes: 60, Address: "203.0.113.1"}); err != nil {
		t.Fatal(err)
	}
	// It comes from another address, where alice is connected too.
	e.main.log = []string{"tcp4-server:203.0.113.7:5555 VERIFY OK: depth=0, CN=cabin", "tcp4-server:203.0.113.7:5555 TLS Error: Auth Username/Password was not provided by peer"}
	e.main.sessions = []mgmt.Session{{Name: "alice", RealAddress: "udp4:203.0.113.7:9", VirtualAddress: "10.8.0.2"}}
	e.s.emergency().tick(ctx)
	st := e.s.emergency().current()
	if len(st.Sources) != 2 || !st.Shared {
		t.Fatalf("state = %+v", st)
	}
	if r := read(t, filepath.Join(e.dir, "rules")); !strings.Contains(r, "-s 203.0.113.7/32 -p udp -m udp --dport 1194 -m statistic --mode random --probability 0.5 -j REDIRECT") {
		t.Errorf("rules:\n%s", r)
	}
	if r := read(t, filepath.Join(e.dir, "stale")); !strings.HasPrefix(r, "203.0.113.7 5555 ") {
		t.Errorf("stale = %q", r)
	}

	// A new agent goes on where the old one stopped, and ends it in time.
	s := New(e.s.cfg, e.s.log, e.s.PKI())
	s.mgmt = e.main
	em := s.emergency()
	em.fake = e.away
	if cur := em.current(); cur == nil || cur.Client != "cabin" || cur.Port != st.Port {
		t.Fatalf("after restart = %+v", cur)
	}
	em.st.Until = time.Now().Add(-time.Second)
	if em.active(ctx) != nil {
		t.Error("active after its time")
	}
	em.tick(ctx)
	if _, err := os.Stat(e.dir); !os.IsNotExist(err) {
		t.Errorf("files left: %v", err)
	}
}

func TestEmergencyRefusals(t *testing.T) {
	e := newEmEnv(t)
	e.container(t, "ok", "")
	ctx := context.Background()
	for name, x := range map[string]struct {
		req  api.EmergencyRequest
		want int
	}{
		"unknown client": {api.EmergencyRequest{Client: "nobody", Minutes: 60}, 404},
		"no name":        {api.EmergencyRequest{Minutes: 60}, 404},
		"no time":        {api.EmergencyRequest{Client: "cabin"}, 400},
		"too long":       {api.EmergencyRequest{Client: "cabin", Minutes: api.EmergencyMaxMinutes + 1}, 400},
		"bad address":    {api.EmergencyRequest{Client: "cabin", Minutes: 60, Address: "0.0.0.0/0"}, 400},
		"every address":  {api.EmergencyRequest{Client: "cabin", Minutes: 60, Address: "0.0.0.0"}, 400},
	} {
		if _, err := e.c.StartEmergency(ctx, x.req); !IsStatus(err, x.want) {
			t.Errorf("%s: %v, want %d", name, err, x.want)
		}
	}
	e.main.sessions = []mgmt.Session{{Name: "cabin", VirtualAddress: "10.8.0.3"}}
	if _, err := e.c.StartEmergency(ctx, api.EmergencyRequest{Client: "cabin", Minutes: 60}); !IsStatus(err, 409) {
		t.Errorf("connected client: %v", err)
	}
	e.main.sessions = nil

	// Revoked: only when asked for; the certificate stays blocked otherwise.
	if _, err := e.c.RevokeCert(ctx, "cabin"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.c.StartEmergency(ctx, api.EmergencyRequest{Client: "cabin", Minutes: 60}); !IsStatus(err, 409) {
		t.Errorf("revoked: %v", err)
	}
	st, err := e.c.StartEmergency(ctx, api.EmergencyRequest{Client: "cabin", Minutes: 60, AllowRevoked: true})
	if err != nil || !st.Active.AllowRevoked {
		t.Errorf("revoked, allowed: %+v, %v", st.Active, err)
	}
	if err := e.c.EndEmergency(ctx); err != nil {
		t.Fatal(err)
	}

	// Revoking the client ends it.
	if _, err := e.c.StartEmergency(ctx, api.EmergencyRequest{Client: "alice", Minutes: 60}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.c.RevokeCert(ctx, "alice"); err != nil {
		t.Fatal(err)
	}
	if st, _ := e.c.Emergency(ctx); st.Active != nil {
		t.Errorf("on for a client revoked meanwhile: %+v", st.Active)
	}
}

// The device still has the certificate from before a renewal: let in. One
// that was revoked for another reason is not.
func TestEmergencyRenewedCertificate(t *testing.T) {
	e := newEmEnv(t)
	e.container(t, "ok", "")
	ctx := context.Background()
	if _, err := e.c.RenewCert(ctx, "cabin", 0); err != nil {
		t.Fatal(err)
	}
	if _, err := e.c.StartEmergency(ctx, api.EmergencyRequest{Client: "cabin", Minutes: 60}); err != nil {
		t.Fatal(err)
	}
	old, _ := e.s.PKI().List(ctx)
	e.main.log = []string{"udp4:203.0.113.7:5 VERIFY ERROR: depth=0, error=certificate revoked: CN=cabin, serial=" + decimal(t, old[0].Serial)}
	if ev := connlog.Parse([]mgmt.LogLine{{Time: time.Now(), Text: e.main.log[0]}}); len(ev) != 1 || ev[0].Serial != old[0].Serial {
		t.Errorf("serial = %+v, want %s", ev, old[0].Serial)
	}
	if l, _ := os.ReadDir(filepath.Join(e.dir, "crl")); len(l) != 0 {
		t.Errorf("renewed certificate blocked: %v", l)
	}
	em := e.s.emergency()
	certs := []pki.Cert{{Name: "cabin", Serial: "0A1F", Status: pki.StatusRevoked}, {Name: "cabin", Serial: "0B", Status: pki.StatusValid, NotAfter: time.Now().AddDate(1, 0, 0)}}
	if err := em.write(em.st, certs); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(e.dir, "crl", "2591")); err != nil { // 0x0A1F, as OpenVPN looks it up
		t.Errorf("revoked certificate not blocked: %v", err)
	}
}

func decimal(t *testing.T, hex string) string {
	t.Helper()
	n, ok := new(big.Int).SetString(hex, 16)
	if !ok {
		t.Fatalf("serial %q", hex)
	}
	return n.String()
}

func TestEmergencyClock(t *testing.T) {
	e := newEmEnv(t)
	em := e.s.emergency()
	now := time.Now().UTC()
	hour := time.Hour
	good := pki.Cert{Serial: "0B", NotAfter: now.AddDate(1, 0, 0)}
	old := pki.Cert{Serial: "0A", NotAfter: now.AddDate(0, 0, 300)}
	if c := em.clock([]pki.Cert{old, good}, "", hour); !c.IsZero() {
		t.Errorf("valid certificate: clock %v", c)
	}
	// The PKI's CA is valid from today on: never before that, never after the end.
	gone := pki.Cert{Serial: "0A", NotAfter: now.Add(-24 * hour)}
	if c := em.clock([]pki.Cert{gone, good}, "A", hour); c.IsZero() || c.After(now.Add(10*time.Minute)) {
		t.Errorf("the log said 0A has expired: clock %v", c)
	}
	e.s.cfg.PKIDir = t.TempDir() // no files: only the end is known
	if c := em.clock([]pki.Cert{gone}, "", hour); !c.Equal(gone.NotAfter.Add(-25 * hour).Truncate(time.Second)) {
		t.Errorf("expired: clock %v, end %v", c, gone.NotAfter)
	}
}

func TestEmergencyContainerProblems(t *testing.T) {
	e := newEmEnv(t)
	ctx := context.Background()
	e.s.restartWait = 300 * time.Millisecond
	_, err := e.c.StartEmergency(ctx, api.EmergencyRequest{Client: "cabin", Minutes: 60})
	if !IsStatus(err, http.StatusBadGateway) || !strings.Contains(err.Error(), "docker compose pull") {
		t.Errorf("old container: %v", err)
	}
	if _, err := os.Stat(e.dir); !os.IsNotExist(err) {
		t.Errorf("left on: %v", err)
	}
	e.s.restartWait = 3 * time.Second
	e.container(t, "error", "no tun device")
	if _, err := e.c.StartEmergency(ctx, api.EmergencyRequest{Client: "cabin", Minutes: 60}); !IsStatus(err, http.StatusBadGateway) || !strings.Contains(err.Error(), "no tun device") {
		t.Errorf("container error: %v", err)
	}
	e.s.cfg.Firewall = FirewallDirect
	if st, err := e.c.Emergency(ctx); err != nil || st.Available || st.Reason == "" {
		t.Errorf("without the container: %+v, %v", st, err)
	}
	if _, err := e.c.StartEmergency(ctx, api.EmergencyRequest{Client: "cabin", Minutes: 60}); !IsStatus(err, http.StatusConflict) {
		t.Errorf("direct mode: %v", err)
	}
}

// The VPN container writes its answer into the folder while it is removed.
func TestRemoveBusyDir(t *testing.T) {
	for range 30 {
		dir := filepath.Join(t.TempDir(), "em")
		if err := os.MkdirAll(filepath.Join(dir, "ccd"), 0o755); err != nil {
			t.Fatal(err)
		}
		done := make(chan struct{})
		go func() {
			defer close(done)
			for i := range 300 { // fails once the folder is gone
				if os.WriteFile(filepath.Join(dir, fmt.Sprint("status", i)), nil, 0o644) != nil {
					return
				}
			}
		}()
		if err := removeBusyDir(dir); err != nil {
			t.Fatal(err)
		}
		<-done
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Fatalf("left behind: %v", err)
		}
	}
}
