package agent

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/shuricksumy/trapdoor/internal/api"
)

func scriptHost(t *testing.T, editable bool) (*Client, string) {
	t.Helper()
	t.Setenv("TD_AGENT_TOKEN", "SECRET")
	dir := filepath.Join(t.TempDir(), "client-scripts")
	h := NewHost("tok", slog.New(slog.NewTextHandler(io.Discard, nil)))
	h.EnableClientScripts(dir, editable)
	srv := httptest.NewServer(h.Handler())
	t.Cleanup(srv.Close)
	return NewClient(srv.URL, "tok", 10*time.Second), dir
}

func TestClientScriptFiles(t *testing.T) {
	ctx := context.Background()
	c, dir := scriptHost(t, true)
	if got, err := c.ClientScripts(ctx); err != nil || len(got.Scripts) != 0 || !got.Editable || got.Dir != dir {
		t.Fatalf("empty: %+v %v", got, err)
	}
	got, err := c.SaveClientScript(ctx, "lights.sh", api.ClientScriptSave{Content: "echo hi\r\n"})
	if err != nil || len(got.Scripts) != 1 || got.Scripts[0].Content != "echo hi\n" || got.Scripts[0].Problem != "" {
		t.Fatalf("saved: %+v %v", got, err)
	}
	v := got.Scripts[0].Version
	// A second one with the name, and an edit of an older version.
	for _, old := range []string{"", "0123456789abcdef"} {
		if _, err := c.SaveClientScript(ctx, "lights.sh", api.ClientScriptSave{Content: "echo no", Version: old}); !isStatus(err, http.StatusConflict) {
			t.Errorf("version %q: %v", old, err)
		}
	}
	if _, err := c.SaveClientScript(ctx, "lights.sh", api.ClientScriptSave{Content: "echo two\n", Version: v}); err != nil {
		t.Error(err)
	}
	// A script the shell cannot read is not saved, and the line is named.
	_, err = c.SaveClientScript(ctx, "bad.sh", api.ClientScriptSave{Content: "echo a\nif true; then\n"})
	if !isStatus(err, http.StatusUnprocessableEntity) || !strings.Contains(err.Error(), "line ") {
		t.Errorf("syntax: %v", err)
	}
	for _, name := range []string{"x.py", ".sh", "..sh", "a%20b.sh", "..%2Fx.sh"} {
		if _, err := c.SaveClientScript(ctx, name, api.ClientScriptSave{Content: "x"}); !isStatus(err, http.StatusBadRequest) {
			t.Errorf("name %q: %v", name, err)
		}
	}

	// Files of the host: helpers are not listed, broken scripts say why, and
	// a link does not show what it leads to.
	secret := filepath.Join(t.TempDir(), "secret")
	for p, s := range map[string]string{filepath.Join(dir, "token"): "T", filepath.Join(dir, "broken.sh"): "fi\n", secret: "SECRET"} {
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(secret, filepath.Join(dir, "link.sh")); err != nil {
		t.Fatal(err)
	}
	got, err = c.ClientScripts(ctx)
	if err != nil || len(got.Scripts) != 3 {
		t.Fatalf("list: %+v %v", got, err)
	}
	for _, s := range got.Scripts {
		if (s.Name == "lights.sh") != (s.Problem == "") || strings.Contains(s.Content, "SECRET") {
			t.Errorf("%+v", s)
		}
	}
	if _, err := c.RunClientScript(ctx, "link.sh", api.ClientScriptRun{}); !isStatus(err, http.StatusConflict) {
		t.Errorf("link run: %v", err)
	}
	if err := c.RemoveClientScript(ctx, "lights.sh"); err != nil {
		t.Error(err)
	}
	if err := c.RemoveClientScript(ctx, "lights.sh"); !isStatus(err, http.StatusNotFound) {
		t.Errorf("removed twice: %v", err)
	}
}

func TestClientScriptsReadOnly(t *testing.T) {
	ctx := context.Background()
	c, dir := scriptHost(t, false)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.sh"), []byte("echo from the host"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := c.SaveClientScript(ctx, "b.sh", api.ClientScriptSave{Content: "x"}); !isStatus(err, http.StatusForbidden) {
		t.Errorf("save: %v", err)
	}
	if err := c.RemoveClientScript(ctx, "a.sh"); !isStatus(err, http.StatusForbidden) {
		t.Errorf("remove: %v", err)
	}
	if res, err := c.RunClientScript(ctx, "a.sh", api.ClientScriptRun{}); err != nil || !res.OK || res.Output != "from the host" {
		t.Errorf("run: %+v %v", res, err)
	}
}

func TestClientScriptRun(t *testing.T) {
	ctx := context.Background()
	c, _ := scriptHost(t, true)
	run := func(script string, env map[string]string) api.ClientScriptResult {
		t.Helper()
		got, err := c.ClientScripts(ctx)
		if err != nil {
			t.Fatal(err)
		}
		in := api.ClientScriptSave{Content: script}
		if len(got.Scripts) > 0 {
			in.Version = got.Scripts[0].Version
		}
		if _, err := c.SaveClientScript(ctx, "t.sh", in); err != nil {
			t.Fatal(err)
		}
		res, err := c.RunClientScript(ctx, "t.sh", api.ClientScriptRun{Env: env})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	// The values are data, and the agent's own environment stays here.
	res := run(`if [ "$TD_EVENT" = online ]; then echo "$TD_CLIENT [$TD_AGENT_TOKEN]"; fi`, map[string]string{"TD_EVENT": "online", "TD_CLIENT": `$(id) "; exit 9`})
	if !res.OK || res.Output != `$(id) "; exit 9 []` {
		t.Errorf("run: %+v", res)
	}
	if res = run("echo oops >&2; exit 3", nil); res.OK || res.ExitCode != 3 || res.Output != "oops" {
		t.Errorf("exit 3: %+v", res)
	}
	if res = run("head -c 50000 /dev/zero | tr '\\0' x", nil); !res.OK || !res.Truncated || len(res.Output) != maxScriptOutput {
		t.Errorf("long output: ok %v truncated %v %d", res.OK, res.Truncated, len(res.Output))
	}
	old := scriptTime
	scriptTime = 300 * time.Millisecond
	t.Cleanup(func() { scriptTime = old })
	start := time.Now()
	if res = run("echo begin; sleep 20", nil); res.OK || res.Output != "begin" || !strings.Contains(res.Error, "stopped after") {
		t.Errorf("slow: %+v", res)
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Errorf("took %s", d)
	}
	for _, k := range []string{"LD_PRELOAD", "PATH", "TD_x", "TD_A=B"} {
		if _, err := c.RunClientScript(ctx, "t.sh", api.ClientScriptRun{Env: map[string]string{k: "x"}}); !isStatus(err, http.StatusBadRequest) {
			t.Errorf("variable %s: %v", k, err)
		}
	}
}
