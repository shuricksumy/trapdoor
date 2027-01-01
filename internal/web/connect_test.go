package web

import (
	"bytes"
	"context"
	"crypto/tls"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/shuricksumy/trapdoor/internal/agent"
	"github.com/shuricksumy/trapdoor/internal/api"
	"github.com/shuricksumy/trapdoor/internal/auth"
	"github.com/shuricksumy/trapdoor/internal/history"
	"github.com/shuricksumy/trapdoor/internal/store"
)

// syncLog collects log lines from several goroutines.
type syncLog struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *syncLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *syncLog) has(s string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Contains(l.b.String(), s)
}

// connectWeb is a web UI that nodes connect to.
type connectWeb struct {
	m   *MultiAgent
	srv *httptest.Server
	db  *store.DB
}

func newConnectWeb(t *testing.T, db *store.DB, secret string) *connectWeb {
	t.Helper()
	local := httptest.NewServer(wgAgent(t, "local-secret"))
	t.Cleanup(local.Close)
	m, err := NewMultiAgent(context.Background(), agent.NewClient(local.URL, "local-secret", 5*time.Second), db, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	h := New(Deps{Agent: m, Hosts: m, Backup: m, JoinSecret: secret, Stats: &history.Stats{DB: db},
		Auth: auth.New(db, auth.Options{}), APIToken: "tok", Location: time.UTC, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}).Handler()
	w := &connectWeb{m: m, db: db, srv: httptest.NewServer(h)}
	t.Cleanup(w.srv.Close)
	return w
}

func (w *connectWeb) token(t *testing.T, name string) string {
	t.Helper()
	tok := "tdj_" + strings.Repeat(name[:1], 30)
	now := time.Now()
	if err := w.db.CreateJoinToken(context.Background(), joinHash(tok), name, now.Unix(), now.Add(time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	return tok
}

func (w *connectWeb) up(name string) bool {
	_, err := w.m.Server(name + ".openvpn").ServerInfo(context.Background())
	return err == nil
}

type testNode struct {
	cert tls.Certificate
	fp   string
	key  *agent.WebKey // nil: does not check the web UI's key
	log  *syncLog
	stop context.CancelFunc
	done chan struct{}
}

func newNode(t *testing.T) *testNode {
	t.Helper()
	dir := t.TempDir()
	cert, fp, err := agent.AgentCert(filepath.Join(dir, "a.crt"), filepath.Join(dir, "a.key"))
	if err != nil {
		t.Fatal(err)
	}
	return &testNode{cert: cert, fp: fp}
}

func (n *testNode) start(t *testing.T, url string, req api.JoinRequest, h http.Handler) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	n.log, n.stop, n.done = &syncLog{}, cancel, make(chan struct{})
	if req.Fingerprint == "" {
		req.Fingerprint = n.fp
	}
	done := n.done
	go func() {
		defer close(done)
		agent.Connect(ctx, slog.New(slog.NewTextHandler(n.log, nil)), url, req, n.cert, n.key, h)
	}()
	t.Cleanup(func() { cancel(); <-done })
}

func eventually(t *testing.T, what string, f func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !f(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("not in time: " + what)
		}
	}
}

func openDB(t *testing.T) *store.DB {
	t.Helper()
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "td.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestNodeConnects(t *testing.T) {
	agent.FastConnectForTest(t)
	ctx := context.Background()
	db := openDB(t)
	w := newConnectWeb(t, db, "")
	n := newNode(t)
	big := bytes.Repeat([]byte("backup"), 1<<20)
	mux := http.NewServeMux()
	mux.Handle("/", wgAgent(t, "node-secret"))
	mux.HandleFunc("GET /v1/backup", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(big) })
	n.start(t, w.srv.URL+"/", api.JoinRequest{Token: w.token(t, "office"), Name: "office", AgentToken: "node-secret"}, mux)
	eventually(t, "connected", func() bool { return w.up("office") })

	hs := w.m.Hosts(ctx)
	if len(hs) != 1 || !hs[0].Connects || hs[0].ConnectedSince == nil || hs[0].URL != "" || hs[0].Error != "" {
		t.Fatalf("node = %+v", hs)
	}
	// Many requests at once share the one connection, next to a long answer.
	var wg sync.WaitGroup
	for range 60 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if !w.up("office") {
				t.Error("a request failed")
			}
		}()
	}
	r, _ := w.m.host("office")
	wg.Add(1)
	go func() {
		defer wg.Done()
		rc, err := r.c.Backup(ctx)
		if err != nil {
			t.Error(err)
			return
		}
		defer func() { _ = rc.Close() }()
		if b, err := io.ReadAll(rc); err != nil || !bytes.Equal(b, big) {
			t.Errorf("backup: %d bytes, %v", len(b), err)
		}
	}()
	wg.Wait()

	// A cut connection comes back without a new token.
	since, _ := r.tunnel.State()
	w.srv.CloseClientConnections()
	r.tunnel.CutForTest()
	eventually(t, "connected again", func() bool {
		s, _ := r.tunnel.State()
		return s.After(since) && w.up("office")
	})

	// So does one to a web UI that restarted: it knows the node as one that connects.
	n.stop()
	<-n.done
	eventually(t, "seen as gone", func() bool {
		h := w.m.Hosts(ctx)
		return h[0].Error != "" && h[0].LastSeen != nil && h[0].ConnectedSince == nil
	})
	w2 := newConnectWeb(t, db, "")
	if h := w2.m.Hosts(ctx); len(h) != 1 || !h[0].Connects || h[0].LastSeen != nil || !strings.Contains(h[0].Error, "not connected") {
		t.Fatalf("after a restart: %+v", h)
	}
	n.start(t, w2.srv.URL, api.JoinRequest{Token: "used", Name: "office", AgentToken: "node-secret"}, mux)
	eventually(t, "connected to the restarted web UI", func() bool { return w2.up("office") })

	// Removed: the node gives up, and is refused when it is started again.
	if err := w2.m.RemoveHost(ctx, "office"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-n.done:
	case <-time.After(5 * time.Second):
		t.Fatal("a removed node keeps trying")
	}
	if !n.log.has("removed in the web UI") || len(w2.m.Hosts(ctx)) != 0 {
		t.Error("after the removal")
	}
}

func TestNodeConnectRefused(t *testing.T) {
	agent.FastConnectForTest(t)
	db := openDB(t)
	secret := strings.Repeat("s", 32)
	w := newConnectWeb(t, db, secret)
	h := wgAgent(t, "node-secret")
	other := newNode(t)
	for name, c := range map[string]struct {
		req  api.JoinRequest
		want string
	}{
		"wrong token":             {api.JoinRequest{Token: "tdj_guess", Name: "a", AgentToken: "node-secret"}, "join token"},
		"no agent token":          {api.JoinRequest{Token: secret, Name: "b"}, "agent token is missing"},
		"bad name":                {api.JoinRequest{Token: secret, Name: "B b", AgentToken: "node-secret"}, "lower-case"},
		"other agent token":       {api.JoinRequest{Token: secret, Name: "c", AgentToken: "something"}, "certificate and token"},
		"someone's certificate":   {api.JoinRequest{Token: secret, Name: "d", AgentToken: "node-secret", Fingerprint: other.fp}, "certificate and token"},
		"first message too large": {api.JoinRequest{Token: strings.Repeat("x", 10_000), Name: "e", AgentToken: "node-secret"}, "not readable"},
	} {
		n := newNode(t)
		n.start(t, w.srv.URL, c.req, h)
		eventually(t, name, func() bool { return n.log.has(c.want) })
		n.stop()
	}
	if hs := w.m.Hosts(context.Background()); len(hs) != 0 {
		t.Errorf("refused nodes were saved: %+v", hs)
	}

	// Silence does not take a place for long, and a plain request is told what is wrong.
	resp, err := http.Get(w.srv.URL + "/api/v1/nodes/connect")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUpgradeRequired {
		t.Errorf("plain request: %d", resp.StatusCode)
	}

	// Something else answers, e.g. a login page.
	login := httptest.NewServer(http.RedirectHandler("https://auth.example.com/", http.StatusFound))
	t.Cleanup(login.Close)
	n := newNode(t)
	n.start(t, login.URL, api.JoinRequest{Token: secret, Name: "f", AgentToken: "node-secret"}, h)
	eventually(t, "login page", func() bool { return n.log.has("login page") && n.log.has("auth.example.com") })
}

// A node moves from "the web UI connects" to "the node connects" and back.
func TestNodeChangesDirection(t *testing.T) {
	agent.FastConnectForTest(t)
	ctx := context.Background()
	w := newConnectWeb(t, openDB(t), "")
	n := newNode(t)
	h := wgAgent(t, "node-secret")
	direct := httptest.NewUnstartedServer(h)
	direct.TLS = &tls.Config{Certificates: []tls.Certificate{n.cert}}
	direct.StartTLS()
	t.Cleanup(direct.Close)
	host := api.Host{Name: "vps", URL: direct.URL, Token: "node-secret", Fingerprint: n.fp}
	if _, err := w.m.AddHost(ctx, host); err != nil {
		t.Fatal(err)
	}
	n.start(t, w.srv.URL, api.JoinRequest{Token: "-", Name: "vps", AgentToken: "node-secret"}, h)
	eventually(t, "connects by itself", func() bool { hs := w.m.Hosts(ctx); return hs[0].Connects && hs[0].Error == "" })
	if _, err := w.m.AddHost(ctx, host); err != nil {
		t.Fatal(err)
	}
	<-n.done
	if hs := w.m.Hosts(ctx); len(hs) != 1 || hs[0].Connects || hs[0].URL != direct.URL || hs[0].Error != "" {
		t.Errorf("back: %+v", hs)
	}
}
