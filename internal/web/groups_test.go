package web

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/shuricksumy/trapdoor/internal/agent"
	"github.com/shuricksumy/trapdoor/internal/api"
	"github.com/shuricksumy/trapdoor/internal/auth"
	"github.com/shuricksumy/trapdoor/internal/config"
	"github.com/shuricksumy/trapdoor/internal/history"
	"github.com/shuricksumy/trapdoor/internal/pki"
	"github.com/shuricksumy/trapdoor/internal/store"
)

// fakeOpenVPN answers on a management port like OpenVPN does.
type fakeOpenVPN struct {
	addr string
	mu   sync.Mutex
	on   []string // connected clients; the client id is the index
	cmds []string
}

func (f *fakeOpenVPN) set(names ...string) {
	f.mu.Lock()
	f.on = names
	f.mu.Unlock()
}

func (f *fakeOpenVPN) did(cmd string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Contains(f.cmds, cmd)
}

func (f *fakeOpenVPN) answer(cmd string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cmds = append(f.cmds, cmd)
	switch {
	case cmd == "version":
		return "OpenVPN Version: OpenVPN 2.7.1 x86_64\r\nEND\r\n"
	case cmd == "load-stats":
		return fmt.Sprintf("SUCCESS: nclients=%d,bytesin=100,bytesout=200\r\n", len(f.on))
	case cmd == "log all":
		return "END\r\n"
	case cmd == "status 3":
		var b strings.Builder
		b.WriteString("TITLE\tOpenVPN\r\nTIME\tx\t1795016741\r\nHEADER\tCLIENT_LIST\tCommon Name\tReal Address\tVirtual Address\tVirtual IPv6 Address\tBytes Received\tBytes Sent\tConnected Since\tConnected Since (time_t)\tUsername\tClient ID\tPeer ID\tData Channel Cipher\r\n")
		for i, n := range f.on {
			fmt.Fprintf(&b, "CLIENT_LIST\t%s\t203.0.113.5:%d\t10.8.0.%d\t\t10\t20\tx\t1795016736\tUNDEF\t%d\t%d\tAES-256-GCM\r\n", n, 4000+i, 2+i, i, i)
		}
		return b.String() + "END\r\n"
	case strings.HasPrefix(cmd, "kill "):
		name, n := strings.TrimPrefix(cmd, "kill "), 0
		f.on = slices.DeleteFunc(f.on, func(s string) bool {
			if s == name {
				n++
			}
			return s == name
		})
		if n == 0 {
			return "ERROR: common name '" + name + "' not found\r\n"
		}
		return fmt.Sprintf("SUCCESS: common name '%s' found, %d client(s) killed\r\n", name, n)
	default:
		return "SUCCESS: done\r\n"
	}
}

func newFakeOpenVPN(t *testing.T) *fakeOpenVPN {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	f := &fakeOpenVPN{addr: l.Addr().String()}
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = c.Close() }()
				for r := bufio.NewReader(c); ; {
					cmd, err := r.ReadString('\n')
					if cmd = strings.TrimSpace(cmd); err != nil || cmd == "quit" {
						return
					}
					_, _ = io.WriteString(c, f.answer(cmd))
				}
			}()
		}
	}()
	return f
}

const mainConf = `port 1194
proto udp
dev tun
topology subnet
server 10.8.0.0 255.255.255.0
ca pki/ca.crt
cert pki/issued/server.crt
key pki/private/server.key
dh none
crl-verify crl.pem
tls-crypt ta.key
client-config-dir ccd
management 127.0.0.1 2080
`

// groupEnv is a web process with its own node (a set-up OpenVPN server) and
// the node "node2" (nothing set up).
type groupEnv struct {
	*testEnv
	srv        *Server
	db         *store.DB
	vpn1, vpn2 *fakeOpenVPN
	dir1, dir2 string
	down2      *bool // node2 does not answer

}

func newGroupEnv(t *testing.T) *groupEnv {
	t.Helper()
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	e := &groupEnv{vpn1: newFakeOpenVPN(t), vpn2: newFakeOpenVPN(t), dir1: t.TempDir(), dir2: t.TempDir(), down2: new(bool)}
	node := func(dir, token, mgmt string, p pki.PKI) http.Handler {
		cfg := config.Agent{Token: token, OpenVPNDir: dir, PKIDir: filepath.Join(dir, "pki"), CCDDir: filepath.Join(dir, "ccd"), MgmtAddr: mgmt,
			CRLCopies: []string{filepath.Join(dir, "crl.pem")}, Firewall: "file"}
		return agent.NewHost(token, log, agent.New(cfg, log, p)).Handler()
	}
	p, err := pki.Init(filepath.Join(e.dir1, "pki"), pki.InitOptions{}, pki.Options{CRLCopies: []string{filepath.Join(e.dir1, "crl.pem")}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Issue(ctx, pki.IssueRequest{Name: "server", Kind: pki.KindServer}); err != nil {
		t.Fatal(err)
	}
	for f, data := range map[string]string{"server.conf": mainConf, "client-template.txt": "client\ndev tun\nproto udp\nremote vpn.example.com 1194\nverb 3\n",
		"ta.key": "-----BEGIN OpenVPN Static key V1-----\n00\n-----END OpenVPN Static key V1-----\n"} {
		if err := os.WriteFile(filepath.Join(e.dir1, f), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	local := httptest.NewServer(node(e.dir1, "local-secret", e.vpn1.addr, p))
	t.Cleanup(local.Close)
	h2 := node(e.dir2, "remote-secret", e.vpn2.addr, nil)
	remote := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if *e.down2 {
			panic(http.ErrAbortHandler)
		}
		h2.ServeHTTP(w, r)
	}))
	remote.Config.ErrorLog = slog.NewLogLogger(log.Handler(), slog.LevelError)
	t.Cleanup(remote.Close)

	if e.db, err = store.Open(ctx, filepath.Join(t.TempDir(), "td.db")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.db.Close() })
	m, err := NewMultiAgent(ctx, agent.NewClient(local.URL, "local-secret", 5*time.Second), e.db, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.AddHost(ctx, api.Host{Name: "node2", URL: remote.URL, Token: "remote-secret", Fingerprint: agent.Fingerprint(remote.Certificate().Raw)}); err != nil {
		t.Fatal(err)
	}
	e.srv = New(Deps{Agent: m, Hosts: m, Stats: &history.Stats{DB: e.db}, Auth: auth.New(e.db, auth.Options{}), Limiter: &auth.Limiter{MaxFailures: 3, MaxUserFailures: 5},
		APIToken: token, Location: time.UTC, Log: log})
	e.testEnv = &testEnv{t: t, h: e.srv.Handler()}
	return e
}

// call sends JSON and wants a status.
func (e *groupEnv) call(method, path, body string, want int) *httptest.ResponseRecorder {
	e.t.Helper()
	req := httptest.NewRequest(method, "/api/v1"+path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	if rec.Code != want {
		e.t.Fatalf("%s %s: %d %s, want %d", method, path, rec.Code, rec.Body, want)
	}
	return rec
}

func (e *groupEnv) servers() []api.ServerSummary {
	e.t.Helper()
	return decode[[]api.ServerSummary](e.t, e.call("GET", "/servers", "", 200))
}

func (e *groupEnv) template() string {
	e.t.Helper()
	data, err := os.ReadFile(filepath.Join(e.dir1, "client-template.txt"))
	if err != nil {
		e.t.Fatal(err)
	}
	return string(data)
}

func TestServerGroup(t *testing.T) {
	e := newGroupEnv(t)
	ctx := context.Background()
	for _, n := range []string{"alice", "bob"} {
		e.call("POST", "/servers/openvpn/certs", `{"name":"`+n+`"}`, 201)
	}
	id := decode[map[string]int64](t, e.call("POST", "/groups", `{"name":"Home VPN","main":"openvpn"}`, 201))["id"]
	group := fmt.Sprintf("/groups/%d", id)
	e.call("POST", "/groups", `{"name":"Again","main":"openvpn"}`, 409)
	e.call("POST", "/groups", `{"name":"Empty","main":"node2.openvpn"}`, 409) // has no clients to give

	// Refused before anything changes.
	e.call("POST", group+"/servers", `{"server":"node2.openvpn","public_host":"bad host","port":1194,"subnet":"10.9.0.0/24"}`, 400)
	e.call("POST", group+"/servers", `{"server":"node2.openvpn","public_host":"vpn.example.com","port":1194,"subnet":"10.9.0.0/24"}`, 400) // the main one's address
	e.call("POST", group+"/servers", `{"server":"node2.openvpn","public_host":"vpn2.example.com","port":1194,"subnet":"10.8.0.0/24"}`, 409)
	if s := e.servers(); len(s) != 2 || len(s[0].Group.Servers) != 1 || strings.Contains(e.template(), "vpn2") {
		t.Fatalf("after refusals: %+v\n%s", s, e.template())
	}

	e.call("POST", group+"/servers", `{"server":"node2.openvpn","public_host":"vpn2.example.com","port":1194,"subnet":"10.9.0.0/24"}`, 201)
	if want := "remote vpn.example.com 1194\nremote vpn2.example.com 1194\nserver-poll-timeout 10\n"; !strings.Contains(e.template(), want) {
		t.Errorf("client template:\n%s", e.template())
	}
	e.srv.Groups.Sync(ctx)
	e.vpn1.set("alice")
	e.vpn2.set("bob")
	s := e.servers()
	if len(s) != 1 || s[0].Name != "Home VPN" || s[0].Clients != 2 || s[0].Connected != 2 {
		t.Fatalf("the group as one server: %+v", s)
	}
	g := s[0].Group
	if len(g.Servers) != 2 || !g.Servers[0].Main || g.Servers[1].ID != "node2.openvpn" || !g.Servers[1].Synced || g.Servers[0].Connected != 1 || g.Servers[1].Connected != 1 ||
		fmt.Sprint(g.OldProfiles) != "[alice bob]" || g.Servers[1].Subnet != "10.9.0.0/24" {
		t.Errorf("group: %+v", g)
	}

	// Everybody's sessions, each with its server; both have OpenVPN's id 0.
	live := decode[api.Sessions](t, e.call("GET", "/servers/openvpn/sessions", "", 200))
	if len(live.Sessions) != 2 || live.Clients != 2 || live.Sessions[0].ClientID == live.Sessions[1].ClientID || live.Sessions[1].Server != "node2.openvpn" {
		t.Fatalf("sessions: %+v", live)
	}
	if err := e.srv.Agent.Server("openvpn").KillSession(ctx, live.Sessions[1].ClientID); err != nil || !e.vpn2.did("client-kill 0") || e.vpn1.did("client-kill 0") {
		t.Errorf("disconnect bob on node2: %v", err)
	}

	// A profile with both servers was downloaded.
	if p := e.call("GET", "/servers/openvpn/certs/alice/ovpn", "", 200).Body.String(); !strings.Contains(p, "remote vpn2.example.com 1194") {
		t.Errorf("profile:\n%s", p)
	}
	if g := e.servers()[0].Group; fmt.Sprint(g.OldProfiles) != "[bob]" {
		t.Errorf("old profiles %v, want bob", g.OldProfiles)
	}

	// node2 is away while bob is revoked: said so until it is back.
	*e.down2 = true
	e.call("POST", "/servers/openvpn/certs/bob/revoke", "", 200)
	e.srv.Groups.Sync(ctx)
	g = e.servers()[0].Group
	if m := g.Servers[1]; m.Synced || fmt.Sprint(m.StillAccepts) != "[bob]" || m.SyncError == "" || m.Connected != -1 || len(g.OldProfiles) != 0 {
		t.Errorf("node2 away: %+v", m)
	}
	*e.down2 = false
	e.srv.Groups.Sync(ctx)
	if m := e.servers()[0].Group.Servers[1]; !m.Synced || len(m.StillAccepts) != 0 {
		t.Errorf("node2 back: %+v", m)
	}
	if !e.vpn2.did("kill bob") {
		t.Error("bob was not disconnected from node2")
	}

	// Nobody removes a server behind the group's back.
	e.call("DELETE", "/servers/node2.openvpn", "", 409)
	e.call("DELETE", "/nodes/node2", "", 409)
	e.call("DELETE", group, "", 409)

	*e.down2 = true
	e.call("DELETE", group+"/servers/node2.openvpn", "", 502)
	*e.down2 = false
	e.call("DELETE", group+"/servers/node2.openvpn", "", 204)
	if strings.Contains(e.template(), "vpn2") || !strings.Contains(e.template(), "remote vpn.example.com 1194") {
		t.Errorf("client template after removing:\n%s", e.template())
	}
	if _, err := os.Stat(filepath.Join(e.dir2, "server.conf")); err == nil {
		t.Error("node2 still has server.conf")
	}
	e.call("DELETE", group, "", 204)
	if s := e.servers(); len(s) != 2 || s[0].Group != nil {
		t.Errorf("after the group: %+v", s)
	}
}

// Settings a member could not use are tried again, though nothing changed on
// the main server: the admin may have put the missing file there.
func TestGroupSettingsTriedAgain(t *testing.T) {
	e := newGroupEnv(t)
	ctx := context.Background()
	id := decode[map[string]int64](t, e.call("POST", "/groups", `{"name":"Home VPN","main":"openvpn"}`, 201))["id"]
	e.call("POST", fmt.Sprintf("/groups/%d/servers", id), `{"server":"node2.openvpn","public_host":"vpn2.example.com","port":1194,"subnet":"10.9.0.0/24"}`, 201)
	conf := filepath.Join(e.dir1, "server.conf")
	raw, err := os.ReadFile(conf)
	if err != nil {
		t.Fatal(err)
	}
	// A folder OpenVPN would not start without.
	if err := os.WriteFile(conf, []byte(string(raw)+"tmp-dir later\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	e.srv.Groups.Sync(ctx)
	if m := e.servers()[0].Group.Servers[1]; !m.Synced || !strings.Contains(m.ConfigError, "later") {
		t.Fatalf("without the folder: %+v", m)
	}
	if err := os.Mkdir(filepath.Join(e.dir2, "later"), 0o755); err != nil {
		t.Fatal(err)
	}
	e.srv.Groups.Sync(ctx)
	if m := e.servers()[0].Group.Servers[1]; m.ConfigError != "" || !m.RestartPending {
		t.Errorf("with the folder: %+v", m)
	}
}

func TestGroupNeeds(t *testing.T) {
	e := newGroupEnv(t)
	id := decode[map[string]int64](t, e.call("POST", "/groups", `{"name":"Home VPN","main":"openvpn"}`, 201))["id"]
	path := fmt.Sprintf("/groups/%d/needs", id)
	if n := decode[api.GroupNeeds](t, e.call("GET", path+"?server=node2.openvpn", "", 200)); !n.Ready || n.Custom || n.OutsideCA || n.Files == nil {
		t.Errorf("an ordinary group: %+v", n)
	}
	conf := filepath.Join(e.dir1, "server.conf")
	if err := os.WriteFile(conf, []byte(mainConf+"client-connect /opt/check.sh\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	n := decode[api.GroupNeeds](t, e.call("GET", path+"?server=node2.openvpn", "", 200))
	if n.Ready || !n.Custom || n.Allowed || len(n.Files) != 2 || n.Files[0].Path != "/opt/check.sh" || n.Files[1].Problem == "" {
		t.Errorf("own script: %+v", n)
	}
	e.call("GET", path+"?host=gone&id=ovpn0", "", 400)
	e.call("GET", "/groups/99/needs?server=node2.openvpn", "", 404)
}

func TestRemoteLines(t *testing.T) {
	got, err := addRemote("client\nremote a 1\n# x\nremote b 2\nverb 3\n", "remote c 3", true)
	if err != nil || got != "client\nremote a 1\n# x\nremote b 2\nremote c 3\nserver-poll-timeout 10\nverb 3\n" {
		t.Errorf("added: %q, %v", got, err)
	}
	if again, err := addRemote(got, "remote d 4", true); err != nil || strings.Count(again, "server-poll-timeout") != 1 {
		t.Errorf("added twice: %q, %v", again, err)
	}
	for what, raw := range map[string]string{"no remote": "client\n", "the same": "remote  c  3\n", "blocks": "<connection>\nremote a 1\n</connection>\n"} {
		if _, err := addRemote(raw, "remote c 3", true); err == nil {
			t.Errorf("%s: accepted", what)
		}
	}
	if got := dropRemote("remote a 1\nremote  c 3\nverb 3\n", "remote c 3"); got != "remote a 1\nverb 3\n" {
		t.Errorf("dropped: %q", got)
	}
	if got := dropRemote("remote c 3\n", "remote c 3"); got != "remote c 3\n" {
		t.Errorf("the last one: %q", got)
	}
}
