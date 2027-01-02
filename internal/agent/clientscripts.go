package agent

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/shuricksumy/trapdoor/internal/api"
	"github.com/shuricksumy/trapdoor/internal/httpx"
)

// Client scripts: what an admin wants to happen when a client goes online or
// offline. They are *.sh files in one folder of the node, edited on the host
// or (TD_SCRIPTS=on) in the web UI. The web process knows who is connected: it
// says when to run which script and with what values. The agent runs it here,
// in the VPN container's network, as nobody and with nothing of its own
// environment, so neither its token nor the keys are in reach.
type clientScripts struct {
	dir      string
	editable bool
	busy     chan struct{} // scripts running at the same time
	mu       sync.Mutex    // changes of the files
}

const (
	maxScriptRuns   = 8
	maxClientScript = 32 << 10 // in JSON it can be twice as long (maxBodyBytes)
	maxScriptOutput = 16 << 10
	nobody          = 65534
)

// scriptTime is how long a client script may take.
var scriptTime = 30 * time.Second

var (
	scriptName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,60}\.sh$`)
	scriptVar  = regexp.MustCompile(`^TD_[A-Z][A-Z_]*$`)
)

// ValidScriptName reports whether a client script may have this name.
func ValidScriptName(s string) bool { return scriptName.MatchString(s) }

// EnableClientScripts serves the scripts in dir; editable lets the web UI
// change them.
func (h *Host) EnableClientScripts(dir string, editable bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.clientScripts = &clientScripts{dir: dir, editable: editable, busy: make(chan struct{}, maxScriptRuns)}
}

func (h *Host) registerClientScripts(mux *http.ServeMux) {
	with := func(f func(*clientScripts, http.ResponseWriter, *http.Request)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			h.mu.RLock()
			c := h.clientScripts
			h.mu.RUnlock()
			if c == nil {
				httpx.WriteError(w, http.StatusNotFound, "this node has no client scripts")
				return
			}
			if n := r.PathValue("name"); n != "" && !scriptName.MatchString(n) {
				httpx.WriteError(w, http.StatusBadRequest, "name: letters, digits, dots, dashes and underscores, ending in .sh")
				return
			}
			f(c, w, r)
		}
	}
	mux.HandleFunc("GET /v1/client-scripts", with((*clientScripts).handleList))
	mux.HandleFunc("PUT /v1/client-scripts/{name}", with((*clientScripts).handleSave))
	mux.HandleFunc("DELETE /v1/client-scripts/{name}", with((*clientScripts).handleRemove))
	mux.HandleFunc("POST /v1/client-scripts/{name}/run", with((*clientScripts).handleRun))
}

func scriptVersion(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:8])
}

// read returns a script; only regular files, so a link cannot show another
// file of this machine in the web UI.
func (c *clientScripts) read(name string) ([]byte, fs.FileInfo, error) {
	p := filepath.Join(c.dir, name)
	fi, err := os.Lstat(p)
	if err != nil {
		return nil, nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, nil, fmt.Errorf("%s is not a regular file", name)
	}
	if fi.Size() > maxClientScript {
		return nil, nil, fmt.Errorf("%s is larger than %d KiB", name, maxClientScript>>10)
	}
	b, err := os.ReadFile(p)
	return b, fi, err
}

func (c *clientScripts) list(ctx context.Context) (api.ClientScripts, error) {
	out := api.ClientScripts{Dir: c.dir, Editable: c.editable, User: "nobody", Scripts: []api.ClientScript{}}
	if os.Getuid() != 0 {
		out.User = ""
	}
	entries, err := os.ReadDir(c.dir)
	if errors.Is(err, fs.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	for _, e := range entries {
		if !scriptName.MatchString(e.Name()) || e.IsDir() {
			continue
		}
		s := api.ClientScript{Name: e.Name()}
		if b, fi, err := c.read(e.Name()); err != nil {
			s.Problem = err.Error()
		} else {
			s.Content, s.Version, s.Modified = string(b), scriptVersion(b), fi.ModTime().UTC()
			s.Problem = checkShell(ctx, b)
			if s.Problem == "" {
				s.Problem = unreadable(c.dir, fi)
			}
		}
		out.Scripts = append(out.Scripts, s)
	}
	return out, nil
}

// unreadable says why nobody cannot run a script that is there.
func unreadable(dir string, fi fs.FileInfo) string {
	if os.Getuid() != 0 {
		return ""
	}
	if fi.Mode().Perm()&0o004 == 0 {
		return fmt.Sprintf("the script runs as nobody, who may not read it: chmod 644 %s", fi.Name())
	}
	for d := dir; ; d = filepath.Dir(d) {
		if st, err := os.Stat(d); err == nil && st.Mode().Perm()&0o001 == 0 {
			return fmt.Sprintf("the script runs as nobody, who may not enter %s: chmod o+x it, or choose another folder with TD_CLIENT_SCRIPTS_DIR", d)
		}
		if d == filepath.Dir(d) {
			return ""
		}
	}
}

// shell is bash where there is one (the image has it).
func shell() string {
	for _, n := range []string{"bash", "sh"} {
		if p, err := exec.LookPath(n); err == nil {
			return p
		}
	}
	return "/bin/sh"
}

// checkShell asks the shell whether the script can be read at all.
func checkShell(ctx context.Context, script []byte) string {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, shell(), "-n", "-s") // reads it, runs nothing
	cmd.Env = []string{"LC_ALL=C"}
	cmd.Stdin = bytes.NewReader(script)
	out, err := cmd.CombinedOutput()
	if err == nil {
		return ""
	}
	// "/bin/bash: line 3: syntax error near …": without the shell's own name.
	msg := strings.TrimSpace(strings.ReplaceAll(string(out), shell()+": ", ""))
	if msg == "" {
		msg = err.Error()
	}
	return msg
}

func (c *clientScripts) handleList(w http.ResponseWriter, r *http.Request) {
	out, err := c.list(r.Context())
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

func (c *clientScripts) mayEdit(w http.ResponseWriter) bool {
	if !c.editable {
		httpx.WriteError(w, http.StatusForbidden, "scripts are read-only on this node: edit them in "+c.dir+", or set TD_SCRIPTS=on for its agent")
	}
	return c.editable
}

func (c *clientScripts) handleSave(w http.ResponseWriter, r *http.Request) {
	var req api.ClientScriptSave
	if !c.mayEdit(w) || !decodeBody(w, r, &req) {
		return
	}
	name := r.PathValue("name")
	content := strings.ReplaceAll(req.Content, "\r\n", "\n")
	if len(content) > maxClientScript || strings.ContainsRune(content, 0) {
		httpx.WriteError(w, http.StatusBadRequest, fmt.Sprintf("a script is text of at most %d KiB", maxClientScript>>10))
		return
	}
	if p := checkShell(r.Context(), []byte(content)); p != "" {
		httpx.WriteError(w, http.StatusUnprocessableEntity, p)
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	cur := ""
	if b, _, err := c.read(name); err == nil {
		cur = scriptVersion(b)
	} else if !errors.Is(err, fs.ErrNotExist) {
		httpx.WriteError(w, http.StatusConflict, err.Error())
		return
	}
	if cur != req.Version {
		msg := "the script was changed meanwhile: reload it"
		if req.Version == "" {
			msg = "there is a script with this name already"
		}
		httpx.WriteError(w, http.StatusConflict, msg)
		return
	}
	err := os.MkdirAll(c.dir, 0o755) //nolint:gosec // nobody reads the scripts here
	if err == nil {
		err = writeAtomic(filepath.Join(c.dir, name), []byte(content), 0o755)
	}
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	c.handleList(w, r)
}

func (c *clientScripts) handleRemove(w http.ResponseWriter, r *http.Request) {
	if !c.mayEdit(w) {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	err := os.Remove(filepath.Join(c.dir, r.PathValue("name")))
	if errors.Is(err, fs.ErrNotExist) {
		httpx.WriteError(w, http.StatusNotFound, "no script "+r.PathValue("name"))
		return
	}
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (c *clientScripts) handleRun(w http.ResponseWriter, r *http.Request) {
	var req api.ClientScriptRun
	if !decodeBody(w, r, &req) {
		return
	}
	for k, v := range req.Env {
		if !scriptVar.MatchString(k) || strings.ContainsRune(v, 0) || len(v) > 4096 {
			httpx.WriteError(w, http.StatusBadRequest, "bad variable "+k)
			return
		}
	}
	name := r.PathValue("name")
	if _, _, err := c.read(name); err != nil {
		status := http.StatusConflict
		if errors.Is(err, fs.ErrNotExist) {
			status, err = http.StatusNotFound, errors.New("no script "+name)
		}
		httpx.WriteError(w, status, err.Error())
		return
	}
	select {
	case c.busy <- struct{}{}:
		defer func() { <-c.busy }()
	case <-r.Context().Done():
		return
	}
	httpx.WriteJSON(w, http.StatusOK, c.run(r.Context(), name, req.Env))
}

// run runs a script and waits for it. What it started in the background ends
// with it.
func (c *clientScripts) run(ctx context.Context, name string, vars map[string]string) api.ClientScriptResult {
	limited, cancel := context.WithTimeout(ctx, scriptTime)
	defer cancel()
	cmd := exec.CommandContext(limited, shell(), filepath.Join(c.dir, name))
	cmd.Dir = c.dir
	cmd.Env = []string{"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin", "HOME=/tmp", "LANG=C.UTF-8"}
	for _, k := range slices.Sorted(maps.Keys(vars)) {
		cmd.Env = append(cmd.Env, k+"="+vars[k])
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if os.Getuid() == 0 {
		cmd.SysProcAttr.Credential = &syscall.Credential{Uid: nobody, Gid: nobody}
	}
	kill := func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.Cancel = kill
	cmd.WaitDelay = time.Second // something it left running has the output open
	var out limitedBuffer
	cmd.Stdout, cmd.Stderr = &out, &out
	start := time.Now()
	err := cmd.Run()
	if cmd.Process != nil {
		_ = kill()
	}
	res := api.ClientScriptResult{OK: err == nil || errors.Is(err, exec.ErrWaitDelay), Millis: time.Since(start).Milliseconds(),
		Output: strings.ToValidUTF8(strings.TrimRight(out.b.String(), "\n"), "�"), Truncated: out.cut}
	var exit *exec.ExitError
	switch {
	case res.OK:
	case limited.Err() != nil && ctx.Err() == nil:
		res.Error = fmt.Sprintf("stopped after %s", scriptTime)
	case errors.As(err, &exit):
		res.ExitCode = exit.ExitCode()
		res.Error = exit.String()
	default:
		res.Error = err.Error()
	}
	return res
}

// limitedBuffer keeps the first maxScriptOutput bytes.
type limitedBuffer struct {
	b   bytes.Buffer
	cut bool
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	n := len(p)
	if room := maxScriptOutput - l.b.Len(); n > room {
		p, l.cut = p[:room], true
	}
	_, _ = l.b.Write(p)
	return n, nil
}

// ClientScripts returns the node's client scripts.
func (c *Client) ClientScripts(ctx context.Context) (api.ClientScripts, error) {
	var out api.ClientScripts
	err := c.doJSON(ctx, http.MethodGet, "/v1/client-scripts", nil, &out)
	return out, err
}

// SaveClientScript writes one and returns all.
func (c *Client) SaveClientScript(ctx context.Context, name string, in api.ClientScriptSave) (api.ClientScripts, error) {
	var out api.ClientScripts
	err := c.doJSON(ctx, http.MethodPut, "/v1/client-scripts/"+name, in, &out)
	return out, err
}

// RemoveClientScript deletes one.
func (c *Client) RemoveClientScript(ctx context.Context, name string) error {
	return c.doJSON(ctx, http.MethodDelete, "/v1/client-scripts/"+name, nil, nil)
}

// RunClientScript runs one and waits for it.
func (c *Client) RunClientScript(ctx context.Context, name string, in api.ClientScriptRun) (api.ClientScriptResult, error) {
	var out api.ClientScriptResult
	err := c.do(ctx, c.slow, http.MethodPost, "/v1/client-scripts/"+name+"/run", in, &out)
	return out, err
}
