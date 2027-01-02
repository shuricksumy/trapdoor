package web

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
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

// fakeScripts is two nodes; the one named "old" has an agent without scripts.
type fakeScripts struct {
	mu   sync.Mutex
	runs []string
	envs []map[string]string
	fail bool
}

type fakeScriptNode struct {
	f    *fakeScripts
	node string
}

func (f *fakeScripts) ScriptNode(n string) (ScriptClient, bool) {
	return fakeScriptNode{f, n}, n == "" || n == "old"
}
func (f *fakeScripts) ScriptNodeNames() []string { return []string{"", "old"} }

func (n fakeScriptNode) ClientScripts(context.Context) (api.ClientScripts, error) {
	if n.node == "old" {
		return api.ClientScripts{}, &agent.APIError{Status: http.StatusNotFound, Message: "Not Found"}
	}
	return api.ClientScripts{Editable: true, Scripts: []api.ClientScript{{Name: "a.sh", Content: "echo SECRET"}, {Name: "b.sh"}}}, nil
}
func (n fakeScriptNode) SaveClientScript(ctx context.Context, _ string, _ api.ClientScriptSave) (api.ClientScripts, error) {
	return n.ClientScripts(ctx)
}
func (fakeScriptNode) RemoveClientScript(context.Context, string) error { return nil }
func (n fakeScriptNode) RunClientScript(_ context.Context, name string, in api.ClientScriptRun) (api.ClientScriptResult, error) {
	n.f.mu.Lock()
	defer n.f.mu.Unlock()
	n.f.runs = append(n.f.runs, name+" "+in.Env["TD_EVENT"]+" "+in.Env["TD_SERVER_ID"]+"/"+in.Env["TD_CLIENT"])
	n.f.envs = append(n.f.envs, in.Env)
	if n.f.fail {
		return api.ClientScriptResult{Error: "exit status 1", ExitCode: 1, Output: "no route"}, nil
	}
	return api.ClientScriptResult{OK: true, Output: "done", Millis: 12}, nil
}

func (f *fakeScripts) take() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := f.runs
	f.runs = nil
	slices.Sort(out)
	return out
}

func TestClientScripts(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "td.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	start := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	now := start
	f := &fakeScripts{}
	srv := New(Deps{Stats: &history.Stats{DB: db}, Auth: auth.New(db, auth.Options{}), APIToken: "tok", Location: time.UTC, Scripts: f,
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: func() time.Time { return now }})
	h := srv.Handler()
	call := func(method, path, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, "/api/v1/client-scripts"+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer tok")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("%s %s: %d %s", method, path, rec.Code, rec.Body)
		}
		return rec
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	connect := func(server, name string, id int, d time.Duration) {
		exec(`INSERT INTO sessions (agent, name, client_id, real_address, virtual_address, connected_at, last_seen, bytes_in, bytes_out)
			VALUES (?, ?, ?, '203.0.113.7:5000', '10.8.0.10', ?, ?, 100, 2000)`, server, name, id, start.Add(d).Unix(), start.Add(d).Unix())
	}
	disconnect := func(name string, d time.Duration) {
		exec(`UPDATE sessions SET disconnected_at = ? WHERE name = ? AND disconnected_at IS NULL`, start.Add(d).Unix(), name)
	}
	check := func(d time.Duration) []string {
		now = start.Add(d)
		srv.checkPresence(ctx)
		srv.scripts.wg.Wait()
		return f.take()
	}
	same := func(got []string, want ...string) {
		t.Helper()
		if !slices.Equal(got, want) {
			t.Fatalf("ran %q, want %q", got, want)
		}
	}

	for _, bad := range []struct{ path, body string }{
		{"/-/a.sh/rule", `{"on":true}`}, {"/-/a.sh/rule", `{"on":true,"online":true,"clients":["anna"]}`}, {"/-/a.txt/rule", `{}`},
	} {
		call(http.MethodPut, bad.path, bad.body, http.StatusBadRequest)
	}
	call(http.MethodPut, "/gone/a.sh/rule", `{"on":true,"online":true}`, http.StatusNotFound)
	// a.sh: everybody, both events. b.sh: only anna, and the server wg0, offline.
	call(http.MethodPut, "/-/a.sh/rule", `{"on":true,"online":true,"offline":true}`, http.StatusOK)
	call(http.MethodPut, "/-/b.sh/rule", `{"on":true,"offline":true,"servers":["wg0"],"clients":["openvpn/anna","openvpn/anna"]}`, http.StatusOK)
	id, err := db.AddOwner(ctx, store.Owner{Kind: "person", Name: "Anna"})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AssignClients(ctx, id, []store.ClientKey{{Server: "openvpn", Name: "anna"}}, nil, false); err != nil {
		t.Fatal(err)
	}

	same(check(0)) // learns
	connect("openvpn", "anna", 1, 5*time.Minute)
	connect("wg0", "bob", 2, 5*time.Minute)
	same(check(5*time.Minute), "a.sh online openvpn/anna", "a.sh online wg0/bob")
	// A quick reconnect is the same visit, and quiet.
	disconnect("anna", 10*time.Minute)
	same(check(10 * time.Minute))
	connect("openvpn", "anna", 3, 11*time.Minute)
	same(check(11 * time.Minute))
	disconnect("anna", 20*time.Minute)
	disconnect("bob", 21*time.Minute)
	same(check(20 * time.Minute))
	f.envs = nil
	same(check(30*time.Minute), "a.sh offline openvpn/anna", "a.sh offline wg0/bob", "b.sh offline openvpn/anna", "b.sh offline wg0/bob")
	for _, e := range f.envs {
		if e["TD_CLIENT"] != "anna" {
			continue
		}
		for k, want := range map[string]string{"TD_OWNER": "Anna", "TD_DISPLAY_NAME": "anna", "TD_REAL_ADDRESS": "203.0.113.7", "TD_VPN_ADDRESS": "10.8.0.10",
			"TD_CONNECTED_AT": "2026-11-20T12:05:00Z", "TD_DISCONNECTED_AT": "2026-11-20T12:20:00Z", "TD_DURATION_SECONDS": "900",
			"TD_BYTES_UPLOADED": "200", "TD_BYTES_DOWNLOADED": "4000", "TD_SESSION": "openvpn-anna-1795176300"} {
			if e[k] != want {
				t.Errorf("%s = %q, want %q", k, e[k], want)
			}
		}
	}

	// A test is noted, a failure too; the old node says what to do.
	f.fail = true
	call(http.MethodPost, "/-/a.sh/test", `{}`, http.StatusOK)
	if e := f.envs[len(f.envs)-1]; e["TD_EVENT"] != "test" || e["TD_TEST"] != "1" || e["TD_CLIENT"] != "my-phone" {
		t.Errorf("test: %v", e)
	}
	call(http.MethodPost, "/-/a.sh/test", `{"event":"online","server":"openvpn","client":"anna"}`, http.StatusOK)
	f.take()
	var nodes []NodeScripts
	if err := json.Unmarshal(call(http.MethodGet, "", "", http.StatusOK).Body.Bytes(), &nodes); err != nil {
		t.Fatal(err)
	}
	if len(nodes) != 2 || !strings.Contains(nodes[1].Error, "update this node") {
		t.Fatalf("nodes: %+v", nodes)
	}
	a := nodes[0].Scripts[0]
	if len(a.Runs) != 6 || a.Runs[0].OK || a.Runs[0].Output != "no route" || a.Runs[0].Client != "anna" || a.Runs[1].Event != "test" || !a.Runs[2].OK {
		t.Errorf("runs: %+v", a.Runs)
	}

	// Deleted clients and servers leave the rules; with nobody left it is off.
	srv.forgetClient(ctx, "openvpn", "anna")
	rules, _ := srv.scriptRules(ctx)
	if r := rules[""]["b.sh"]; !r.On || len(r.Clients) != 0 || len(r.Servers) != 1 {
		t.Errorf("after the client: %+v", r)
	}
	srv.forgetServer(ctx, "wg0")
	rules, _ = srv.scriptRules(ctx)
	if r := rules[""]["b.sh"]; r.On || len(r.Servers) != 0 {
		t.Errorf("after the server: %+v", r)
	}
	if !rules[""]["a.sh"].On {
		t.Error("the rule for everybody was turned off")
	}
	call(http.MethodDelete, "/-/a.sh", "", http.StatusNoContent)
	rules, _ = srv.scriptRules(ctx)
	runs, _ := db.ScriptRuns(ctx, "")
	if _, ok := rules[""]["a.sh"]; ok || len(runs["a.sh"]) != 0 {
		t.Error("the deleted script left something")
	}

	// Scripts may have passwords in them: not for viewers.
	req := httptest.NewRequest(http.MethodGet, "/api/v1/client-scripts", nil)
	rec := httptest.NewRecorder()
	srv.adminOnly(srv.handleClientScripts)(rec, req.WithContext(context.WithValue(req.Context(), ctxKey{}, Principal{Role: auth.RoleViewer})))
	if rec.Code != http.StatusForbidden || strings.Contains(rec.Body.String(), "SECRET") {
		t.Errorf("viewer: %d %s", rec.Code, rec.Body)
	}
}

func TestScriptRunsKept(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "td.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	for i := range 60 {
		if err := db.AddScriptRun(ctx, store.ScriptRun{Script: "a.sh", Time: time.Unix(int64(i), 0), OK: true}); err != nil {
			t.Fatal(err)
		}
	}
	if runs, err := db.ScriptRuns(ctx, ""); err != nil || len(runs["a.sh"]) != 50 || runs["a.sh"][0].Time.Unix() != 59 {
		t.Fatalf("%d %v", len(runs["a.sh"]), err)
	}
	if _, err := db.DeleteHistory(ctx, time.Unix(55, 0)); err != nil {
		t.Fatal(err)
	}
	if runs, _ := db.ScriptRuns(ctx, ""); len(runs["a.sh"]) != 5 {
		t.Errorf("after retention: %d", len(runs["a.sh"]))
	}
}
