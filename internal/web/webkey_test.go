package web

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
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
	"github.com/shuricksumy/trapdoor/internal/config"
	"github.com/shuricksumy/trapdoor/internal/wsconn"
)

// keyNode is a node that checks the web UI's key fp ("" = does not yet).
func keyNode(t *testing.T, fp string) (*testNode, http.Handler) {
	t.Helper()
	n := newNode(t)
	key, err := agent.LoadWebKey(filepath.Join(t.TempDir(), "web.json"), fp)
	if err != nil {
		t.Fatal(err)
	}
	n.key = key
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	h := agent.NewHost("node-secret", log, agent.New(config.Agent{Token: "node-secret", OpenVPNDir: t.TempDir(), CCDDir: t.TempDir(), MgmtAddr: "127.0.0.1:1"}, log, nil))
	h.SetWebKey(key)
	return n, h.Handler()
}

func (w *connectWeb) call(t *testing.T, method, path string, want int) api.WebKey {
	t.Helper()
	req, _ := http.NewRequest(method, w.srv.URL+"/api/v1/nodes"+path, nil)
	req.Header.Set("Authorization", "Bearer tok")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != want {
		t.Fatalf("%s %s: %d %s", method, path, resp.StatusCode, b)
	}
	if bytes.Contains(b, []byte("PRIVATE KEY")) {
		t.Fatal("the answer has the private key")
	}
	var k api.WebKey
	if want == http.StatusOK {
		if err := json.Unmarshal(b, &k); err != nil {
			t.Fatal(err)
		}
	}
	return k
}

func (w *connectWeb) checks(name string) string {
	for _, h := range w.m.Hosts(context.Background()) {
		if h.Name == name && h.Error == "" {
			return h.WebKey
		}
	}
	return "-"
}

func TestWebKey(t *testing.T) {
	agent.FastConnectForTest(t)
	db := openDB(t)
	w := newConnectWeb(t, db, "")
	k1 := w.call(t, "GET", "/key", 200)
	if again := w.call(t, "GET", "/key", 200); again.Fingerprint != k1.Fingerprint || k1.Previous != nil || time.Since(k1.CreatedAt) > time.Minute {
		t.Fatalf("key %+v, again %+v", k1, again)
	}
	w.call(t, "DELETE", "/key/previous", 404)

	// One node with the key, one from before it.
	n, h := keyNode(t, k1.Fingerprint)
	n.start(t, w.srv.URL, api.JoinRequest{Token: w.token(t, "office"), Name: "office", AgentToken: "node-secret"}, h)
	old, oldH := keyNode(t, "")
	old.start(t, w.srv.URL, api.JoinRequest{Token: w.token(t, "vps"), Name: "vps", AgentToken: "node-secret"}, oldH)
	eventually(t, "both connected", func() bool { return w.checks("office") == k1.Fingerprint && w.checks("vps") == "" })
	if !n.log.has("key_checked=true") || !old.log.has("key_checked=false") {
		t.Error("the nodes' logs")
	}

	// The check is turned on from here, and used from the next connection on.
	w.call(t, "POST", "/vps/key", 204)
	if w.checks("vps") != k1.Fingerprint {
		t.Error("vps does not check")
	}
	w.call(t, "POST", "/nobody/key", 409)
	r, _ := w.m.host("vps")
	r.tunnel.CutForTest()
	eventually(t, "vps connects with the check", func() bool { return old.log.has("key_checked=true") && w.checks("vps") == k1.Fingerprint })

	// A node that is away during the change gets the new key when it is back.
	n.stop()
	<-n.done
	eventually(t, "office is gone", func() bool { return w.checks("office") == "-" })
	k2 := w.call(t, "POST", "/key/replace", 200)
	if k2.Fingerprint == k1.Fingerprint || k2.Previous == nil || k2.Previous.Fingerprint != k1.Fingerprint ||
		len(k2.Updated) != 1 || k2.Updated[0] != "vps" || k2.Failed["office"] == "" {
		t.Fatalf("replaced: %+v", k2)
	}
	w.call(t, "POST", "/key/replace", 409)
	w2 := newConnectWeb(t, db, "") // both keys survive a restart
	n.start(t, w2.srv.URL, api.JoinRequest{Name: "office", AgentToken: "node-secret"}, h)
	eventually(t, "office has the new key", func() bool { return w2.checks("office") == k2.Fingerprint })

	// The old key ends: who still expects it stays away, and sends nothing.
	w2.call(t, "DELETE", "/key/previous", 204)
	if k := w2.call(t, "GET", "/key", 200); k.Previous != nil || k.Fingerprint != k2.Fingerprint {
		t.Fatalf("ended: %+v", k)
	}
	late, lateH := keyNode(t, k1.Fingerprint)
	late.start(t, w2.srv.URL, api.JoinRequest{Token: w2.token(t, "late"), Name: "late", AgentToken: "node-secret"}, lateH)
	eventually(t, "late refuses", func() bool { return late.log.has("does not have the web UI's key") })
	if w2.checks("late") != "-" {
		t.Error("late is connected")
	}
	r, _ = w2.m.host("office")
	r.tunnel.CutForTest()
	eventually(t, "office comes back with the new key", func() bool { return w2.checks("office") == k2.Fingerprint })
}

// Someone in between, with a certificate the outside accepts, learns nothing.
func TestWebKeyImpostor(t *testing.T) {
	agent.FastConnectForTest(t)
	w := newConnectWeb(t, openDB(t), "")
	own := w.call(t, "GET", "/key", 200)
	certPEM, keyPEM, err := agent.NewSelfSigned("trapdoor web UI", x509.ExtKeyUsageClientAuth)
	if err != nil {
		t.Fatal(err)
	}
	fake, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var heard []byte
	tries := 0
	note := func(r io.Reader) {
		b := make([]byte, 4096)
		n, _ := r.Read(b)
		mu.Lock()
		defer mu.Unlock()
		heard, tries = append(heard, b[:n]...), tries+1
	}
	heardNothing := func(what string, n *testNode) {
		t.Helper()
		mu.Lock()
		defer mu.Unlock()
		if bytes.Contains(heard, []byte("node-secret")) || bytes.Contains(heard, []byte("tdj_secret")) || bytes.Contains(heard, []byte("{")) {
			t.Errorf("%s: it heard %q", what, heard)
		}
		if !n.log.has("nothing was sent") {
			t.Errorf("%s: the log does not say so", what)
		}
		heard, tries = nil, 0
	}
	tried := func() bool { mu.Lock(); defer mu.Unlock(); return tries > 1 }
	req := api.JoinRequest{Token: "tdj_secret", Name: "office", AgentToken: "node-secret"}

	// It claims to have a key, with one of its own.
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := wsconn.Accept(w, r, http.Header{agent.WebKeyHeader: {own.Fingerprint}})
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		if _, line, err := agent.NewKeyLink(r.Context(), conn, fake); err == nil {
			note(line)
		}
	}))
	t.Cleanup(srv.Close)
	n, h := keyNode(t, own.Fingerprint)
	n.start(t, srv.URL, req, h)
	eventually(t, "two tries", tried)
	n.stop()
	<-n.done
	heardNothing("a false key", n)

	// It answers like a web UI from before the key.
	plain := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := wsconn.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		note(conn)
	}))
	t.Cleanup(plain.Close)
	n, h = keyNode(t, own.Fingerprint)
	n.start(t, plain.URL, req, h)
	eventually(t, "two tries", tried)
	n.stop()
	<-n.done
	heardNothing("no key", n)
}

// A node that the web UI connects to checks the key too when it joins.
func TestWebKeyJoin(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	w := newConnectWeb(t, openDB(t), "")
	k := w.call(t, "GET", "/key", 200)
	n, h := keyNode(t, k.Fingerprint)
	direct := httptest.NewUnstartedServer(h)
	direct.TLS = &tls.Config{Certificates: []tls.Certificate{n.cert}}
	direct.StartTLS()
	t.Cleanup(direct.Close)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	req := api.JoinRequest{Token: "tdj_wrong", Name: "vps", URL: direct.URL, Fingerprint: n.fp, AgentToken: "node-secret"}
	if err := agent.Join(ctx, log, w.srv.URL, req, n.cert, n.key); err == nil || !strings.Contains(err.Error(), "join token") {
		t.Fatalf("wrong token: %v", err)
	}
	req.Token = w.token(t, "vps")
	other := newNode(t)
	stolen := req
	stolen.Fingerprint = other.fp
	if err := agent.Join(ctx, log, w.srv.URL, stolen, n.cert, n.key); err == nil {
		t.Fatal("joined with the fingerprint of someone else's certificate")
	}
	if err := agent.Join(ctx, log, w.srv.URL, req, n.cert, n.key); err != nil {
		t.Fatal(err)
	}
	if hs := w.m.Hosts(ctx); len(hs) != 1 || hs[0].Connects || hs[0].URL != direct.URL || hs[0].WebKey != k.Fingerprint || hs[0].Error != "" {
		t.Errorf("joined: %+v", hs)
	}
}
