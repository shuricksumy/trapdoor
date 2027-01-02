package web

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/shuricksumy/trapdoor/internal/agent"
	"github.com/shuricksumy/trapdoor/internal/api"
	"github.com/shuricksumy/trapdoor/internal/httpx"
	"github.com/shuricksumy/trapdoor/internal/store"
)

// Client scripts run when a client goes online or offline. The files are on
// the nodes and run there (agent/clientscripts.go). Here is when: which events
// and which clients, of any server on any node. What counts as online and
// offline is the same as for the messages (presence.go).

const settingClientScripts = "client_scripts"

// ownNode is the web UI's own node in the API's paths; it cannot be a node's
// name (hostPattern).
const ownNode = "-"

// ScriptClient is a node's agent, for its client scripts.
type ScriptClient interface {
	ClientScripts(ctx context.Context) (api.ClientScripts, error)
	SaveClientScript(ctx context.Context, name string, in api.ClientScriptSave) (api.ClientScripts, error)
	RemoveClientScript(ctx context.Context, name string) error
	RunClientScript(ctx context.Context, name string, in api.ClientScriptRun) (api.ClientScriptResult, error)
}

// ScriptNodes finds a node's agent by its name ("" = the own one).
type ScriptNodes interface {
	ScriptNode(name string) (ScriptClient, bool)
	ScriptNodeNames() []string
}

// ScriptNode implements ScriptNodes.
func (m *MultiAgent) ScriptNode(name string) (ScriptClient, bool) {
	if name == "" {
		return m.local, true
	}
	r, ok := m.host(name)
	return r.c, ok
}

// ScriptNodeNames implements ScriptNodes: the own node first.
func (m *MultiAgent) ScriptNodeNames() []string { return append([]string{""}, m.hostList()...) }

// ScriptRule is when a script runs.
type ScriptRule struct {
	On      bool `json:"on"`
	Online  bool `json:"online"`
	Offline bool `json:"offline"`
	// Only these servers ("vps.openvpn") and / or clients ("vps.openvpn/anna");
	// both empty: every client of every server.
	Servers []string `json:"servers"`
	Clients []string `json:"clients"`
}

func (r ScriptRule) wants(ev presenceEvent) bool {
	if !r.On || (ev.online && !r.Online) || (!ev.online && !r.Offline) {
		return false
	}
	if len(r.Servers)+len(r.Clients) == 0 {
		return true
	}
	return slices.Contains(r.Servers, ev.agent) || slices.Contains(r.Clients, ev.agent+"/"+ev.name)
}

// scriptRules are all rules: node → script → rule.
type scriptRules map[string]map[string]ScriptRule

type scriptJob struct {
	node, script string
	event        string
	key          store.ClientKey
	env          map[string]string
}

// scriptRunner runs each script's events one after the other, so "offline"
// cannot overtake "online"; the scripts do not wait for each other.
type scriptRunner struct {
	rulesMu sync.Mutex // the setting
	mu      sync.Mutex
	queues  map[string][]scriptJob // "node/script"; there while it is worked on
	wg      sync.WaitGroup         // tests wait for it
}

// maxScriptQueue: a script slower than its events loses the newest ones.
const maxScriptQueue = 200

func (s *Server) scriptRules(ctx context.Context) (scriptRules, error) {
	all := scriptRules{}
	_, err := s.Stats.DB.Setting(ctx, settingClientScripts, &all)
	return all, err
}

// changeScriptRules edits the setting.
func (s *Server) changeScriptRules(ctx context.Context, edit func(scriptRules) bool) error {
	s.scripts.rulesMu.Lock()
	defer s.scripts.rulesMu.Unlock()
	all, err := s.scriptRules(ctx)
	if err != nil || !edit(all) {
		return err
	}
	return s.Stats.DB.SetSetting(ctx, settingClientScripts, all)
}

// forgetInScripts takes a deleted client, or (name "") a removed server with
// its clients, out of the rules. A rule that was only for them is turned off:
// without any it would be for everybody.
func (s *Server) forgetInScripts(ctx context.Context, server, name string) error {
	return s.changeScriptRules(ctx, func(all scriptRules) bool {
		changed := false
		for _, rules := range all {
			for script, r := range rules {
				before := len(r.Servers) + len(r.Clients)
				if name == "" {
					r.Servers = slices.DeleteFunc(r.Servers, func(x string) bool { return x == server })
				}
				r.Clients = slices.DeleteFunc(r.Clients, func(x string) bool {
					return x == server+"/"+name || name == "" && strings.HasPrefix(x, server+"/")
				})
				after := len(r.Servers) + len(r.Clients)
				if after == before {
					continue
				}
				r.On = r.On && after > 0
				rules[script], changed = r, true
			}
		}
		return changed
	})
}

func (s *Server) registerClientScriptRoutes(mux *http.ServeMux) {
	// Admins only, also to look: a script may have a password in it.
	mux.HandleFunc("GET /api/v1/client-scripts", s.adminOnly(s.handleClientScripts))
	mux.HandleFunc("PUT /api/v1/client-scripts/{node}/{name}", s.adminOnly(s.onScript(s.handleSaveClientScript)))
	mux.HandleFunc("DELETE /api/v1/client-scripts/{node}/{name}", s.adminOnly(s.onScript(s.handleRemoveClientScript)))
	mux.HandleFunc("PUT /api/v1/client-scripts/{node}/{name}/rule", s.adminOnly(s.onScript(s.handleScriptRule)))
	mux.HandleFunc("POST /api/v1/client-scripts/{node}/{name}/test", s.adminOnly(s.onScript(s.handleTestScript)))
}

// NodeScripts are a node's scripts with their rules and runs.
type NodeScripts struct {
	Node     string         `json:"node"` // "" = the own one
	Error    string         `json:"error,omitempty"`
	Dir      string         `json:"dir,omitempty"`
	Editable bool           `json:"editable"`
	User     string         `json:"user,omitempty"`
	Scripts  []ScriptOnNode `json:"scripts"`
}

// ScriptOnNode is a script, when it runs and how it went.
type ScriptOnNode struct {
	api.ClientScript
	Rule ScriptRule        `json:"rule"`
	Runs []store.ScriptRun `json:"runs"`
	// Missing: it has a rule, but its file is gone.
	Missing bool `json:"missing,omitempty"`
}

func (s *Server) handleClientScripts(w http.ResponseWriter, r *http.Request) {
	out := []NodeScripts{}
	if s.Scripts == nil {
		httpx.WriteJSON(w, http.StatusOK, out)
		return
	}
	rules, err := s.scriptRules(r.Context())
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	names := s.Scripts.ScriptNodeNames()
	out = make([]NodeScripts, len(names))
	var wg sync.WaitGroup
	for i, n := range names {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out[i] = s.nodeScripts(r.Context(), n, rules[n])
		}()
	}
	wg.Wait()
	httpx.WriteJSON(w, http.StatusOK, out)
}

func (s *Server) nodeScripts(ctx context.Context, node string, rules map[string]ScriptRule) NodeScripts {
	out := NodeScripts{Node: node, Scripts: []ScriptOnNode{}}
	c, ok := s.Scripts.ScriptNode(node)
	if !ok {
		out.Error = "this node was removed"
		return out
	}
	cctx, cancel := context.WithTimeout(ctx, hostInfoTimeout)
	defer cancel()
	got, err := c.ClientScripts(cctx)
	if err != nil {
		out.Error = err.Error()
		if agent.IsStatus(err, http.StatusNotFound) {
			out.Error = "update this node: its trapdoor has no client scripts yet"
		}
		return out
	}
	out.Dir, out.Editable, out.User = got.Dir, got.Editable, got.User
	runs, err := s.Stats.DB.ScriptRuns(ctx, node)
	if err != nil {
		s.Log.Warn("client scripts: runs not read", "err", err)
	}
	add := func(f api.ClientScript, missing bool) {
		x := ScriptOnNode{ClientScript: f, Rule: cleanRule(rules[f.Name]), Runs: runs[f.Name], Missing: missing}
		if x.Runs == nil {
			x.Runs = []store.ScriptRun{}
		}
		out.Scripts = append(out.Scripts, x)
	}
	there := map[string]bool{}
	for _, f := range got.Scripts {
		there[f.Name] = true
		add(f, false)
	}
	for _, name := range slices.Sorted(maps.Keys(rules)) {
		if !there[name] && rules[name].On {
			add(api.ClientScript{Name: name}, true)
		}
	}
	return out
}

// cleanRule has lists in the JSON, never null, without doubles.
func cleanRule(r ScriptRule) ScriptRule {
	for _, l := range []*[]string{&r.Servers, &r.Clients} {
		c := slices.Clone(*l)
		slices.Sort(c)
		if *l = slices.Compact(c); *l == nil {
			*l = []string{}
		}
	}
	return r
}

// scriptReq is the script a request is about.
type scriptReq struct {
	node, name string
	c          ScriptClient
}

func (q scriptReq) target() string {
	if q.node == "" {
		return q.name
	}
	return q.node + "/" + q.name
}

func (s *Server) onScript(h func(http.ResponseWriter, *http.Request, scriptReq)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := scriptReq{node: r.PathValue("node"), name: r.PathValue("name")}
		if q.node == ownNode {
			q.node = ""
		} else if !hostPattern.MatchString(q.node) {
			httpx.WriteError(w, http.StatusNotFound, "no node "+q.node)
			return
		}
		if !agent.ValidScriptName(q.name) {
			httpx.WriteError(w, http.StatusBadRequest, "name: letters, digits, dots, dashes and underscores, ending in .sh")
			return
		}
		ok := s.Scripts != nil
		if ok {
			q.c, ok = s.Scripts.ScriptNode(q.node)
		}
		if !ok {
			httpx.WriteError(w, http.StatusNotFound, "no node "+q.node)
			return
		}
		h(w, r, q)
	}
}

func (s *Server) handleSaveClientScript(w http.ResponseWriter, r *http.Request, q scriptReq) {
	var req api.ClientScriptSave
	if !decodeJSON(w, r, &req) {
		return
	}
	if _, err := q.c.SaveClientScript(r.Context(), q.name, req); err != nil {
		s.agentError(w, err)
		return
	}
	s.audit(r, "clientscript.save", q.target())
	s.answerNode(w, r, q.node)
}

func (s *Server) answerNode(w http.ResponseWriter, r *http.Request, node string) {
	rules, err := s.scriptRules(r.Context())
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	httpx.WriteJSON(w, http.StatusOK, s.nodeScripts(r.Context(), node, rules[node]))
}

func (s *Server) handleRemoveClientScript(w http.ResponseWriter, r *http.Request, q scriptReq) {
	// A file that is gone already: what is known about it goes.
	if err := q.c.RemoveClientScript(r.Context(), q.name); err != nil && !agent.IsStatus(err, http.StatusNotFound) {
		s.agentError(w, err)
		return
	}
	ctx := context.WithoutCancel(r.Context())
	err := s.changeScriptRules(ctx, func(all scriptRules) bool {
		delete(all[q.node], q.name)
		return true
	})
	if err == nil {
		err = s.Stats.DB.ForgetScriptRuns(ctx, q.node, q.name)
	}
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.audit(r, "clientscript.remove", q.target())
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleScriptRule(w http.ResponseWriter, r *http.Request, q scriptReq) {
	var rule ScriptRule
	if !decodeJSON(w, r, &rule) {
		return
	}
	if rule.On && !rule.Online && !rule.Offline {
		httpx.WriteError(w, http.StatusBadRequest, "choose when it runs: online, offline or both")
		return
	}
	for _, c := range rule.Clients {
		if srv, name, ok := strings.Cut(c, "/"); !ok || srv == "" || name == "" {
			httpx.WriteError(w, http.StatusBadRequest, "clients: <server>/<client>")
			return
		}
	}
	rule = cleanRule(rule)
	if err := s.changeScriptRules(r.Context(), func(all scriptRules) bool {
		if all[q.node] == nil {
			all[q.node] = map[string]ScriptRule{}
		}
		all[q.node][q.name] = rule
		return true
	}); err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	state := "off"
	if rule.On {
		state = "on"
	}
	s.audit(r, "clientscript.rule", q.target()+" "+state)
	httpx.WriteJSON(w, http.StatusOK, rule)
}

// ScriptTest is the body of POST …/test: whom it is about. Empty: an example.
type ScriptTest struct {
	Event  string `json:"event"` // what $TD_EVENT says: test (default), online, offline
	Server string `json:"server"`
	Client string `json:"client"`
}

// handleTestScript runs a script now, whether it is on or not.
func (s *Server) handleTestScript(w http.ResponseWriter, r *http.Request, q scriptReq) {
	var t ScriptTest
	if !decodeJSON(w, r, &t) {
		return
	}
	if t.Event == "" {
		t.Event = "test"
	}
	if t.Event != "test" && t.Event != "online" && t.Event != "offline" {
		httpx.WriteError(w, http.StatusBadRequest, "event: test, online or offline")
		return
	}
	now := s.Now().UTC()
	ev := presenceEvent{agent: t.Server, name: t.Client, online: t.Event != "offline", at: now, from: "203.0.113.5:51820", visit: now.Add(-time.Hour)}
	var env map[string]string
	if t.Client == "" {
		ev.agent, ev.name = "openvpn", "my-phone"
		env = scriptEnv(ev, scriptFacts{server: "OpenVPN", typ: api.TypeOpenVPN, display: "My phone", owner: "Anna", device: "Phone",
			email: "anna@example.com", visit: store.Visit{Address: "10.8.0.10", In: 1 << 20, Out: 5 << 20}})
	} else {
		env = scriptEnv(ev, s.scriptFacts(r.Context(), []presenceEvent{ev})(r.Context(), ev))
	}
	env["TD_EVENT"] = t.Event
	env["TD_TEST"] = "1"
	s.audit(r, "clientscript.test", q.target())
	res, err := s.runScript(r.Context(), q.c, scriptJob{node: q.node, script: q.name, event: "test", key: store.ClientKey{Server: ev.agent, Name: ev.name}, env: env})
	if err != nil {
		s.agentError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}

// runScript runs a script on its node and notes how it went.
func (s *Server) runScript(ctx context.Context, c ScriptClient, j scriptJob) (api.ClientScriptResult, error) {
	start := s.Now().UTC()
	res, err := c.RunClientScript(ctx, j.script, api.ClientScriptRun{Env: j.env})
	run := store.ScriptRun{Node: j.node, Script: j.script, Time: start, Event: j.event, Server: j.key.Server, Client: j.key.Name,
		OK: res.OK, Error: res.Error, Output: res.Output, Millis: res.Millis}
	if err != nil {
		run.Error = err.Error()
	}
	if dbErr := s.Stats.DB.AddScriptRun(context.WithoutCancel(ctx), run); dbErr != nil {
		s.Log.Warn("client script: run not noted", "err", dbErr)
	}
	return res, err
}

// runClientScripts queues the scripts that want these events.
func (s *Server) runClientScripts(ctx context.Context, events []presenceEvent) {
	if s.Scripts == nil {
		return
	}
	all, err := s.scriptRules(ctx)
	if err != nil {
		s.Log.Warn("client scripts: rules not read", "err", err)
		return
	}
	wanted := func(ev presenceEvent) bool {
		for _, rules := range all {
			for _, r := range rules {
				if r.wants(ev) {
					return true
				}
			}
		}
		return false
	}
	events = slices.DeleteFunc(slices.Clone(events), func(ev presenceEvent) bool { return !wanted(ev) })
	if len(events) == 0 {
		return
	}
	slices.SortStableFunc(events, func(a, b presenceEvent) int { return a.at.Compare(b.at) })
	facts := s.scriptFacts(ctx, events)
	for _, ev := range events {
		env := scriptEnv(ev, facts(ctx, ev))
		for node, rules := range all {
			for script, r := range rules {
				if r.wants(ev) {
					s.queueScript(ctx, scriptJob{node: node, script: script, event: env["TD_EVENT"], key: store.ClientKey{Server: ev.agent, Name: ev.name}, env: env})
				}
			}
		}
	}
}

func (s *Server) queueScript(ctx context.Context, j scriptJob) {
	q := &s.scripts
	key := j.node + "/" + j.script
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.queues == nil {
		q.queues = map[string][]scriptJob{}
	}
	waiting, working := q.queues[key]
	if len(waiting) >= maxScriptQueue {
		s.Log.Warn("client script: too slow for its events, one is left out", "node", j.node, "script", j.script, "client", j.key.Name)
		return
	}
	q.queues[key] = append(waiting, j)
	if working {
		return
	}
	q.wg.Add(1)
	go func() {
		defer q.wg.Done()
		for {
			q.mu.Lock()
			l := q.queues[key]
			if len(l) == 0 || ctx.Err() != nil {
				delete(q.queues, key)
				q.mu.Unlock()
				return
			}
			next := l[0]
			q.queues[key] = l[1:]
			q.mu.Unlock()
			c, ok := s.Scripts.ScriptNode(next.node)
			if !ok {
				continue // the node was removed
			}
			if res, err := s.runScript(ctx, c, next); err != nil || !res.OK {
				s.Log.Warn("client script failed", "node", next.node, "script", next.script, "client", next.key.Name, "err", err, "result", res.Error)
			}
		}
	}()
}

// scriptFacts is what is known about an event's client.
type scriptFacts struct {
	server, typ, display, owner, device, email string
	visit                                      store.Visit
}

// scriptFacts reads what the events' clients need once, and returns how to
// look one up. What cannot be read is left empty: the event counts.
func (s *Server) scriptFacts(ctx context.Context, events []presenceEvent) func(context.Context, presenceEvent) scriptFacts {
	db := s.Stats.DB
	flags := map[string]map[string]bool{} // all of them: presenceNames wants a choice
	for _, ev := range events {
		if flags[ev.agent] == nil {
			flags[ev.agent] = map[string]bool{}
		}
		flags[ev.agent][ev.name] = true
	}
	names := s.presenceNames(ctx, events, flags)
	types := map[string]string{}
	if s.Agent != nil {
		if info, err := s.Agent.Info(ctx); err == nil {
			for _, x := range info.Servers {
				types[x.ID] = x.Type
			}
		}
	}
	places, _ := db.Placements(ctx)
	owners, devices := map[int64]string{}, map[int64]string{}
	if l, err := db.Owners(ctx); err == nil {
		for _, o := range l {
			owners[o.ID] = o.Name
		}
	}
	if l, err := db.Devices(ctx); err == nil {
		for _, d := range l {
			devices[d.ID] = d.Name
		}
	}
	emails := map[string]map[string]string{}
	for id := range flags {
		emails[id], _ = db.ClientEmails(ctx, id)
	}
	return func(ctx context.Context, ev presenceEvent) scriptFacts {
		k := store.ClientKey{Server: ev.agent, Name: ev.name}
		f := scriptFacts{server: names[ev.agent], typ: types[ev.agent], display: names[ev.agent+"/"+ev.name], email: emails[ev.agent][ev.name],
			owner: owners[places[k].Owner], device: devices[places[k].Device]}
		f.visit, _ = db.VisitSince(ctx, k, ev.visit)
		return f
	}
}

// scriptEnv are a script's variables. Every one is always set, so that
// "set -u" works. web/src/lib/clientScripts.js explains them in the editor.
func scriptEnv(ev presenceEvent, f scriptFacts) map[string]string {
	or := func(a, b string) string {
		if a == "" {
			return b
		}
		return a
	}
	env := map[string]string{
		"TD_EVENT":            "online",
		"TD_CLIENT":           ev.name,
		"TD_DISPLAY_NAME":     or(f.display, ev.name),
		"TD_OWNER":            f.owner,
		"TD_DEVICE":           f.device,
		"TD_CLIENT_EMAIL":     f.email,
		"TD_SERVER_ID":        ev.agent,
		"TD_SERVER_NAME":      or(f.server, ev.agent),
		"TD_SERVER_TYPE":      f.typ,
		"TD_VPN_ADDRESS":      f.visit.Address,
		"TD_REAL_ADDRESS":     host(ev.from),
		"TD_CONNECTED_AT":     ev.visit.UTC().Format(time.RFC3339),
		"TD_DISCONNECTED_AT":  "",
		"TD_DURATION_SECONDS": "",
		"TD_BYTES_UPLOADED":   "",
		"TD_BYTES_DOWNLOADED": "",
		"TD_SESSION":          fmt.Sprintf("%s-%s-%d", ev.agent, ev.name, ev.visit.Unix()),
		"TD_TEST":             "",
	}
	if !ev.online {
		env["TD_EVENT"] = "offline"
		env["TD_DISCONNECTED_AT"] = ev.at.UTC().Format(time.RFC3339)
		env["TD_DURATION_SECONDS"] = strconv.FormatInt(max(0, int64(ev.at.Sub(ev.visit).Seconds())), 10)
		env["TD_BYTES_UPLOADED"] = strconv.FormatInt(f.visit.In, 10)
		env["TD_BYTES_DOWNLOADED"] = strconv.FormatInt(f.visit.Out, 10)
	}
	for k, v := range env {
		env[k] = strings.ReplaceAll(v, "\x00", "")
	}
	return env
}
