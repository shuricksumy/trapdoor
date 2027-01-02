package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"regexp"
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

// A group of OpenVPN servers looks like one server to the rest of the web
// process: GroupAgent lists only its main server, whose sessions are those of
// every server in the group. Clients are changed on the main server; Groups
// gives its state to the members, at once after a change and again until each
// of them has it.

// groupEvery is how often the members are compared with the main server.
const groupEvery = 30 * time.Second

// groupCallTimeout bounds a question to one server of a group.
const groupCallTimeout = 5 * time.Second

// Groups keeps the server groups.
type Groups struct {
	Agent Agent // every server, members too
	DB    *store.DB
	Now   func() time.Time
	Warn  func(msg string, args ...any)

	kick chan struct{}
	// syncMu: one sync at a time, and none while a server is added or removed.
	syncMu sync.Mutex

	mu    sync.Mutex
	state map[string]memberState // by server id
	own   map[string]ownFiles    // by main server id
}

// ownFiles: what the main server's settings need that trapdoor does not copy.
type ownFiles struct{ files, outsideCA bool }

type memberState struct {
	synced     bool
	err        string
	still      []string
	info       api.GroupInfo
	restartErr string // why the last restart after a change failed
}

// NewGroups returns the groups kept in db.
func NewGroups(a Agent, db *store.DB) *Groups {
	return &Groups{Agent: a, DB: db, Now: time.Now, Warn: func(string, ...any) {}, kick: make(chan struct{}, 1), state: map[string]memberState{}, own: map[string]ownFiles{}}
}

// Kick asks for a sync soon; it never waits.
func (g *Groups) Kick() {
	select {
	case g.kick <- struct{}{}:
	default:
	}
}

// Watch keeps the members up to date.
func (g *Groups) Watch(ctx context.Context) {
	t := time.NewTicker(groupEvery)
	defer t.Stop()
	for {
		g.Sync(ctx)
		select {
		case <-ctx.Done():
			return
		case <-g.kick:
		case <-t.C:
		}
	}
}

// Sync gives every member that differs the main server's clients.
func (g *Groups) Sync(ctx context.Context) {
	g.syncMu.Lock()
	defer g.syncMu.Unlock()
	groups, err := g.DB.Groups(ctx)
	if err != nil {
		g.Warn("groups", "err", err)
		return
	}
	var wg sync.WaitGroup
	for _, gr := range groups {
		if len(gr.Members) == 0 {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			g.syncGroup(ctx, gr)
		}()
	}
	wg.Wait()
}

func (g *Groups) syncGroup(ctx context.Context, gr store.Group) {
	main := g.Agent.Server(gr.Main)
	st, err := main.GroupState(ctx)
	if err != nil {
		for _, m := range gr.Members {
			g.mu.Lock()
			s := g.state[m.Server]
			s.synced, s.err = false, "the main server does not answer: "+err.Error()
			g.state[m.Server] = s
			g.mu.Unlock()
		}
		return
	}
	g.mu.Lock()
	g.own[gr.Main] = ownFiles{st.Seed.Custom || st.Seed.OutsideCA, st.Seed.OutsideCA}
	g.mu.Unlock()
	revoked := map[string]string{} // serial → client, still refused by the main server
	// With an outside CA nobody gets in with a certificate of trapdoor's.
	if certs, err := main.ListCerts(ctx); err == nil && !st.Seed.OutsideCA {
		for _, c := range certs {
			if c.Current && c.Status == api.CertRevoked && g.Now().Before(c.NotAfter) {
				revoked[c.Serial] = c.Name
			}
		}
	}
	serials := make([]string, 0, len(revoked))
	for s := range revoked {
		serials = append(serials, s)
	}
	slices.Sort(serials)
	var wg sync.WaitGroup
	for _, m := range gr.Members {
		wg.Add(1)
		go func() {
			defer wg.Done()
			info, err := g.syncMember(ctx, m, st)
			s := memberState{synced: err == nil, info: info}
			if err == nil {
				if m.Hash != st.Hash || !slices.Equal(m.Revoked, serials) {
					err = g.DB.MemberSynced(ctx, m.Server, st.Hash, serials, g.Now())
				}
				if err != nil {
					g.Warn("group: sync not recorded", "server", m.Server, "err", err)
				}
			} else {
				s.err = err.Error()
				for _, sn := range serials {
					if !slices.Contains(m.Revoked, sn) {
						s.still = append(s.still, revoked[sn])
					}
				}
				slices.Sort(s.still)
			}
			g.mu.Lock()
			was := g.state[m.Server]
			s.restartErr = was.restartErr
			if err == nil && !info.RestartPending {
				s.restartErr = ""
			}
			g.state[m.Server] = s
			g.mu.Unlock()
			if s.err != "" && (was.err == "" || len(was.still) != len(s.still)) { // not every 30 seconds
				g.Warn("group: a server does not have the current clients", "server", m.Server, "still_accepts", len(s.still), "err", s.err)
			}
		}()
	}
	wg.Wait()
}

// syncMember asks the member itself what it has: it may have been restored
// from a backup since.
func (g *Groups) syncMember(ctx context.Context, m store.GroupMember, st api.GroupState) (api.GroupInfo, error) {
	c := g.Agent.Server(m.Server)
	cctx, cancel := context.WithTimeout(ctx, groupCallTimeout)
	defer cancel()
	info, err := c.Group(cctx)
	if err != nil {
		return info, err
	}
	if !info.Member {
		return info, errors.New("it does not follow the group any more; remove it from the group and add it again")
	}
	// Settings it could not use are tried again: a missing file may be there now.
	if info.Hash == st.Hash && info.ConfigError == "" {
		return info, nil
	}
	return c.SetGroupState(ctx, st)
}

// GroupAgent is an Agent that shows each group as its main server.
type GroupAgent struct {
	Agent
	G *Groups
}

func (a *GroupAgent) group(ctx context.Context, main string) (store.Group, bool) {
	groups, err := a.G.DB.Groups(ctx)
	if err != nil {
		return store.Group{}, false
	}
	i := slices.IndexFunc(groups, func(g store.Group) bool { return g.Main == main })
	if i < 0 {
		return store.Group{}, false
	}
	return groups[i], true
}

// Info lists the servers with the members of a group under its main server.
func (a *GroupAgent) Info(ctx context.Context) (api.AgentInfo, error) {
	info, err := a.Agent.Info(ctx)
	if err != nil {
		return info, err
	}
	groups, err := a.G.DB.Groups(ctx)
	if err != nil || len(groups) == 0 {
		return info, err
	}
	byID := map[string]api.ServerInfo{}
	for _, s := range info.Servers {
		byID[s.ID] = s
	}
	get := func(id string) api.ServerInfo {
		if s, ok := byID[id]; ok {
			return s
		}
		host, _, _ := strings.Cut(id, ".") // its node does not answer, or it is gone there
		if host == id {
			host = ""
		}
		return api.ServerInfo{ID: id, Type: api.TypeOpenVPN, Name: id, Host: host, MgmtError: "the node does not answer"}
	}
	member := map[string]bool{}
	for _, g := range groups {
		a.G.mu.Lock()
		own := a.G.own[g.Main]
		a.G.mu.Unlock()
		out := api.Group{ID: g.ID, Name: g.Name, OldProfiles: g.OldClients, OwnFiles: own.files, OutsideCA: own.outsideCA}
		main := get(g.Main)
		out.Servers = append(out.Servers, api.GroupServer{ServerInfo: main, Main: true, Synced: true, Connected: -1})
		for _, m := range g.Members {
			member[m.Server] = true
			gs := api.GroupServer{ServerInfo: get(m.Server), Remote: m.Remote, Connected: -1}
			a.G.mu.Lock()
			st := a.G.state[m.Server]
			a.G.mu.Unlock()
			gs.Synced, gs.SyncError, gs.StillAccepts = st.synced, st.err, st.still
			gs.ConfigError, gs.RestartPending, gs.RestartError = st.info.ConfigError, st.info.RestartPending, st.restartErr
			if !m.SyncedAt.IsZero() {
				at := m.SyncedAt
				gs.SyncedAt = &at
			}
			out.Servers = append(out.Servers, gs)
		}
		if _, ok := byID[g.Main]; !ok {
			info.Servers = append(info.Servers, main)
		}
		for i := range info.Servers {
			if info.Servers[i].ID == g.Main {
				info.Servers[i].Name, info.Servers[i].Group = g.Name, &out
			}
		}
	}
	info.Servers = slices.DeleteFunc(info.Servers, func(s api.ServerInfo) bool { return member[s.ID] })
	return info, nil
}

// Server returns the group for its main server; members and other servers
// are themselves.
func (a *GroupAgent) Server(id string) AgentClient {
	c := a.Agent.Server(id)
	if g, ok := a.group(context.Background(), id); ok && len(g.Members) > 0 {
		return &groupClient{AgentClient: c, g: g, a: a}
	}
	return c
}

// groupClient is the main server of a group, with everybody who is connected
// to any of its servers.
type groupClient struct {
	AgentClient
	g store.Group
	a *GroupAgent
}

// memberShift makes session ids unique over the servers: OpenVPN counts its
// clients from 0 on each. 40 bits are left for its own number.
const memberShift = 40

// each asks every server of the group at the same time; index 0 is the main one.
func (c *groupClient) each(fn func(i int, s AgentClient, m store.GroupMember) error) []error {
	errs := make([]error, 1+len(c.g.Members))
	var wg sync.WaitGroup
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if i == 0 {
				errs[0] = fn(0, c.AgentClient, store.GroupMember{Server: c.g.Main})
				return
			}
			m := c.g.Members[i-1]
			errs[i] = fn(i, c.a.Agent.Server(m.Server), m)
		}()
	}
	wg.Wait()
	return errs
}

// allFailed is the first error when no server answered.
func allFailed(errs []error) error {
	for _, err := range errs {
		if err == nil {
			return nil
		}
	}
	return errs[0]
}

// Sessions are the sessions of every server that answers.
func (c *groupClient) Sessions(ctx context.Context) (api.Sessions, error) {
	got := make([]api.Sessions, 1+len(c.g.Members))
	errs := c.each(func(i int, s AgentClient, m store.GroupMember) (err error) {
		cctx, cancel := context.WithTimeout(ctx, groupCallTimeout)
		defer cancel()
		got[i], err = s.Sessions(cctx)
		for j := range got[i].Sessions {
			x := &got[i].Sessions[j]
			x.Server = m.Server
			x.ClientID += m.ID << memberShift
		}
		return err
	})
	if err := allFailed(errs); err != nil {
		return api.Sessions{}, err
	}
	out := api.Sessions{Sessions: []api.Session{}}
	for i, s := range got {
		if errs[i] != nil {
			continue
		}
		if s.Time.After(out.Time) {
			out.Time = s.Time
		}
		out.Clients += s.Clients
		out.BytesIn += s.BytesIn
		out.BytesOut += s.BytesOut
		out.Sessions = append(out.Sessions, s.Sessions...)
	}
	return out, nil
}

func (c *groupClient) KillSession(ctx context.Context, id int64) error {
	n := id >> memberShift
	if n == 0 {
		return c.AgentClient.KillSession(ctx, id)
	}
	for _, m := range c.g.Members {
		if m.ID == n {
			return c.a.Agent.Server(m.Server).KillSession(ctx, id&(1<<memberShift-1))
		}
	}
	return &agent.APIError{Status: http.StatusNotFound, Message: "no such session"}
}

// RestartServer restarts the main server, then the others that have new
// settings, one after another: a client always has a server to go to.
func (c *groupClient) RestartServer(ctx context.Context, req api.RestartRequest) (api.RestartResult, error) {
	res, err := c.AgentClient.RestartServer(ctx, req)
	if err == nil && res.OK {
		go c.a.G.restartMembers(context.WithoutCancel(ctx), c.g, req)
	}
	return res, err
}

func (g *Groups) restartMembers(ctx context.Context, gr store.Group, req api.RestartRequest) {
	g.Sync(ctx)
	for _, m := range gr.Members {
		c := g.Agent.Server(m.Server)
		if info, err := c.Group(ctx); err != nil || !info.RestartPending {
			continue // away: it restarts with its node, or by hand
		}
		res, err := c.RestartServer(ctx, req)
		why := res.Error
		if err != nil {
			why = err.Error()
		}
		g.mu.Lock()
		s := g.state[m.Server]
		s.restartErr, s.info.RestartPending = why, why != ""
		g.state[m.Server] = s
		g.mu.Unlock()
		if why != "" {
			g.Warn("group: a server was not restarted with the new settings, the rest are left as they are", "server", m.Server, "err", why)
			return
		}
	}
}

// KillName disconnects the client wherever it is.
func (c *groupClient) KillName(ctx context.Context, name string) (int, error) {
	n := make([]int, 1+len(c.g.Members))
	errs := c.each(func(i int, s AgentClient, _ store.GroupMember) (err error) {
		n[i], err = s.KillName(ctx, name)
		return err
	})
	total := 0
	for _, x := range n {
		total += x
	}
	return total, allFailed(errs)
}

// ConnLog has the connection attempts on every server.
func (c *groupClient) ConnLog(ctx context.Context) (api.ConnLog, error) {
	got := make([]api.ConnLog, 1+len(c.g.Members))
	errs := c.each(func(i int, s AgentClient, _ store.GroupMember) (err error) {
		cctx, cancel := context.WithTimeout(ctx, groupCallTimeout)
		defer cancel()
		got[i], err = s.ConnLog(cctx)
		return err
	})
	var out api.ConnLog
	for _, l := range got {
		out.Events = append(out.Events, l.Events...)
	}
	slices.SortStableFunc(out.Events, func(a, b api.ConnEvent) int { return a.Time.Compare(b.Time) })
	return out, allFailed(errs)
}

// SetShaping sets the speed limits on every server; the answer is the main one's.
func (c *groupClient) SetShaping(ctx context.Context, in api.Shaping) (api.ShapingState, error) {
	var out api.ShapingState
	errs := c.each(func(i int, s AgentClient, _ store.GroupMember) error {
		st, err := s.SetShaping(ctx, in)
		if i == 0 {
			out = st
		}
		return err
	})
	for i, m := range c.g.Members {
		if errs[i+1] != nil {
			c.a.G.Warn("group: speed limits not set", "server", m.Server, "err", errs[i+1])
		}
	}
	return out, errs[0]
}

// The client template.

var remoteLine = regexp.MustCompile(`^\s*remote\s`)

// pollLine makes a client try the next server after 10 seconds without an
// answer; OpenVPN's default is two minutes.
const pollLine = "server-poll-timeout 10"

// firstRemote is the main server's "remote" line.
func firstRemote(raw string) string {
	for _, l := range strings.Split(raw, "\n") {
		if remoteLine.MatchString(l) {
			return strings.Join(strings.Fields(l), " ")
		}
	}
	return ""
}

// addRemote puts a server's line after the last "remote" line.
func addRemote(raw, remote string, poll bool) (string, error) {
	lines := strings.Split(strings.TrimRight(raw, "\n"), "\n")
	last := -1
	for i, l := range lines {
		f := strings.Fields(l)
		switch {
		case len(f) > 0 && f[0] == "<connection>":
			return "", errors.New("the client template has <connection> blocks: change them to \"remote\" lines first")
		case len(f) > 0 && f[0] == "server-poll-timeout":
			poll = false
		case strings.Join(f, " ") == remote:
			return "", fmt.Errorf("the client template has %q already", remote)
		case remoteLine.MatchString(l):
			last = i
		}
	}
	if last < 0 {
		return "", errors.New("the client template has no \"remote\" line")
	}
	add := []string{remote}
	if poll {
		add = append(add, pollLine)
	}
	return strings.Join(slices.Insert(lines, last+1, add...), "\n") + "\n", nil
}

// dropRemote takes a server's line out again, never the last one.
func dropRemote(raw, remote string) string {
	lines := strings.Split(raw, "\n")
	n := 0
	for _, l := range lines {
		if remoteLine.MatchString(l) {
			n++
		}
	}
	return strings.Join(slices.DeleteFunc(lines, func(l string) bool {
		return n > 1 && strings.Join(strings.Fields(l), " ") == remote
	}), "\n")
}

func (g *Groups) editTemplate(ctx context.Context, main string, fn func(string) (string, error)) error {
	c := g.Agent.Server(main)
	t, err := c.ClientTemplate(ctx)
	if err != nil {
		return err
	}
	raw, err := fn(t.Raw)
	if err != nil || raw == t.Raw {
		return err
	}
	_, err = c.SaveClientTemplate(ctx, api.ClientTemplateUpdate{BaseVersion: t.Version, Raw: raw})
	return err
}

// The API.

func (s *Server) registerGroupRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/v1/groups", s.adminOnly(s.handleAddGroup))
	mux.HandleFunc("PUT /api/v1/groups/{id}", s.adminOnly(s.handleRenameGroup))
	mux.HandleFunc("DELETE /api/v1/groups/{id}", s.adminOnly(s.handleRemoveGroup))
	mux.HandleFunc("GET /api/v1/groups/{id}/needs", s.adminOnly(s.handleGroupNeeds))
	mux.HandleFunc("POST /api/v1/groups/{id}/servers", s.adminOnly(s.handleAddGroupServer))
	mux.HandleFunc("DELETE /api/v1/groups/{id}/servers/{member}", s.adminOnly(s.handleRemoveGroupServer))
	mux.HandleFunc("POST /api/v1/groups/{id}/sync", s.adminOnly(s.handleSyncGroup))
}

// kickGroups starts a sync after every change: most of them are about clients.
func (s *Server) kickGroups(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r)
		if s.Groups != nil && r.Method != http.MethodGet && r.Method != http.MethodHead {
			s.Groups.Kick()
		}
	})
}

func groupName(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" || len(s) > 60 || strings.ContainsAny(s, "\r\n") {
		return "", errors.New("name: 1-60 characters")
	}
	return s, nil
}

func (s *Server) handleAddGroup(w http.ResponseWriter, r *http.Request) {
	var req api.NewGroup
	if !decodeJSON(w, r, &req) {
		return
	}
	name, err := groupName(req.Name)
	if err != nil {
		httpx.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	if s.Groups == nil {
		httpx.WriteError(w, http.StatusNotFound, "no servers")
		return
	}
	// Only a server whose clients can be given to others.
	if _, err := s.Groups.Agent.Server(req.Main).GroupState(r.Context()); err != nil {
		s.agentError(w, err)
		return
	}
	id, err := s.Groups.DB.AddGroup(r.Context(), name, req.Main)
	if err != nil {
		s.groupError(w, err)
		return
	}
	s.audit(r, "group.add", name+": "+req.Main)
	httpx.WriteJSON(w, http.StatusCreated, map[string]int64{"id": id})
}

func (s *Server) groupError(w http.ResponseWriter, err error) {
	if errors.Is(err, store.ErrInGroup) {
		httpx.WriteError(w, http.StatusConflict, err.Error())
		return
	}
	httpx.WriteError(w, http.StatusInternalServerError, err.Error())
}

// profileTaken notes that a client got its profile with every server of the group.
func (s *Server) profileTaken(ctx context.Context, server, client string) {
	if s.Groups == nil {
		return
	}
	if err := s.Groups.DB.ProfileTaken(context.WithoutCancel(ctx), server, client); err != nil {
		s.Log.Warn("group: profile not noted", "server", server, "err", err)
	}
}

func firstServer(id string) bool {
	return id == agent.DefaultServerID || strings.HasSuffix(id, "."+agent.DefaultServerID)
}

// groupOf names the group that has a server matching is ("" = none).
func (s *Server) groupOf(ctx context.Context, is func(server string) bool) (string, error) {
	if s.Groups == nil {
		return "", nil
	}
	groups, err := s.Groups.DB.Groups(ctx)
	if err != nil {
		return "", err
	}
	for _, g := range groups {
		if is(g.Main) || slices.ContainsFunc(g.Members, func(m store.GroupMember) bool { return is(m.Server) }) {
			return g.Name, nil
		}
	}
	return "", nil
}

// notInGroup answers 409 when a matching server is in a group: removing it
// behind the group's back would leave clients with an address that is gone.
func (s *Server) notInGroup(w http.ResponseWriter, r *http.Request, is func(server string) bool) bool {
	name, err := s.groupOf(r.Context(), is)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return false
	}
	if name != "" {
		httpx.WriteError(w, http.StatusConflict, "in the server group "+name+": remove it from the group first")
		return false
	}
	return true
}

// groupByID answers 404 when there is no such group.
func (s *Server) groupByID(w http.ResponseWriter, r *http.Request) (store.Group, bool) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if s.Groups == nil {
		httpx.WriteError(w, http.StatusNotFound, "no such group")
		return store.Group{}, false
	}
	groups, err := s.Groups.DB.Groups(r.Context())
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return store.Group{}, false
	}
	i := slices.IndexFunc(groups, func(g store.Group) bool { return g.ID == id })
	if i < 0 {
		httpx.WriteError(w, http.StatusNotFound, "no such group")
		return store.Group{}, false
	}
	return groups[i], true
}

func (s *Server) handleRenameGroup(w http.ResponseWriter, r *http.Request) {
	g, ok := s.groupByID(w, r)
	if !ok {
		return
	}
	var req api.NewGroup
	if !decodeJSON(w, r, &req) {
		return
	}
	name, err := groupName(req.Name)
	if err != nil {
		httpx.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.Groups.DB.RenameGroup(r.Context(), g.ID, name); err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.audit(r, "group.rename", g.Name+" → "+name)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleRemoveGroup(w http.ResponseWriter, r *http.Request) {
	g, ok := s.groupByID(w, r)
	if !ok {
		return
	}
	if len(g.Members) > 0 {
		httpx.WriteError(w, http.StatusConflict, "remove the other servers from the group first")
		return
	}
	if err := s.Groups.DB.RemoveGroup(r.Context(), g.ID); err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.audit(r, "group.remove", g.Name)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleSyncGroup(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.groupByID(w, r); !ok {
		return
	}
	s.Groups.Sync(r.Context())
	w.WriteHeader(http.StatusNoContent)
}

// handleGroupNeeds says what the admin has to put on a node before a server
// there can follow the group: ?server=<id> for one that exists, or
// ?host=<node>&id=<id> for one that is to be added.
func (s *Server) handleGroupNeeds(w http.ResponseWriter, r *http.Request) {
	g, ok := s.groupByID(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*groupCallTimeout)
	defer cancel()
	st, err := s.Groups.Agent.Server(g.Main).GroupState(ctx)
	if err != nil {
		s.agentError(w, err)
		return
	}
	// Only what the question needs: no keys, and nothing about the clients.
	seed := st.Seed
	seed.TLSKey, seed.DH = nil, nil
	req := api.GroupCheck{Host: r.URL.Query().Get("host"), ID: r.URL.Query().Get("id"), State: api.GroupState{Subnet: st.Subnet, PKI: api.GroupPKI{CA: st.PKI.CA}, Seed: seed}}
	if id := r.URL.Query().Get("server"); id != "" {
		req.Host, req.Server = "", id
		if h, sid, ok := strings.Cut(id, "."); ok {
			req.Host, req.Server = h, sid
		}
	}
	needs, err := s.Groups.Agent.CheckGroup(ctx, req)
	if agent.IsStatus(err, http.StatusNotFound) { // before 0.29
		own := seed.Custom || seed.OutsideCA
		needs, err = api.GroupNeeds{Custom: seed.Custom, OutsideCA: seed.OutsideCA, Files: []api.GroupFile{}, Outdated: own, Ready: !own}, nil
	}
	if err != nil {
		s.agentError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, needs)
}

func (s *Server) handleAddGroupServer(w http.ResponseWriter, r *http.Request) {
	g, ok := s.groupByID(w, r)
	if !ok {
		return
	}
	var req api.NewGroupServer
	if !decodeJSON(w, r, &req) {
		return
	}
	id, res, err := s.addGroupServer(r.Context(), g, req)
	if err != nil {
		var ae *agent.APIError
		if errors.As(err, &ae) {
			s.agentError(w, err)
		} else {
			httpx.WriteError(w, http.StatusBadRequest, err.Error())
		}
		return
	}
	s.audit(r, "group.server.add", g.Name+": "+id)
	httpx.WriteJSON(w, http.StatusCreated, res)
}

var publicHost = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]{0,251}[A-Za-z0-9])?$`)

func (s *Server) addGroupServer(ctx context.Context, g store.Group, req api.NewGroupServer) (string, api.SetupResult, error) {
	var none api.SetupResult
	gs := s.Groups
	gs.syncMu.Lock()
	defer gs.syncMu.Unlock()
	req.PublicHost = strings.TrimSpace(req.PublicHost)
	if _, err := netip.ParseAddr(req.PublicHost); err != nil && !publicHost.MatchString(req.PublicHost) {
		return "", none, errors.New("the public address must be a hostname or an IP address")
	}
	if req.PublicPort == 0 {
		req.PublicPort = req.Port
	}
	if req.Port < 1 || req.Port > 65535 || req.PublicPort < 1 || req.PublicPort > 65535 {
		return "", none, errors.New("ports must be 1-65535")
	}
	main := gs.Agent.Server(g.Main)
	info, err := main.ServerInfo(ctx)
	if err != nil {
		return "", none, err
	}
	// One protocol for the group: the profile has one for all its servers.
	proto := strings.TrimRight(info.Proto, "46")
	if proto == "" {
		conf, err := main.ServerConfig(ctx)
		if err != nil {
			return "", none, err
		}
		proto = strings.TrimRight(conf.Settings.Proto, "46")
	}
	remote := fmt.Sprintf("remote %s %d", req.PublicHost, req.PublicPort)
	tmpl, err := main.ClientTemplate(ctx)
	if err != nil {
		return "", none, err
	}
	if _, err := addRemote(tmpl.Raw, remote, false); err != nil { // before anything is made
		return "", none, err
	}
	st, err := main.GroupState(ctx)
	if err != nil {
		return "", none, err
	}
	certs, err := main.ListCerts(ctx)
	if err != nil {
		return "", none, err
	}
	var clients []string // who needs a new profile; with an outside CA trapdoor makes none
	for _, c := range certs {
		if !st.Seed.OutsideCA && c.Current && c.Status == api.CertValid && c.Kind != "server" {
			clients = append(clients, c.Name)
		}
	}

	id, created := req.Server, false
	if id == "" {
		p := proto
		if p != "tcp" {
			p = "udp"
		}
		si, err := gs.Agent.CreateServer(ctx, api.CreateServer{Type: api.TypeOpenVPN, Host: req.Host, ID: req.ID, Name: req.Name, Port: req.Port, Proto: p})
		if err != nil {
			return "", none, err
		}
		id, created = si.ID, true
	}
	member := gs.Agent.Server(id)
	undo := func() {
		if created {
			if err := member.RemoveServer(context.WithoutCancel(ctx)); err != nil {
				gs.Warn("group: a server that could not join is still there", "server", id, "err", err)
			}
		}
	}
	// In the database first: a member nobody knows of would never get a revocation.
	if err := gs.DB.AddGroupMember(ctx, g.ID, store.GroupMember{Server: id, Remote: remote}, clients, gs.Now()); err != nil {
		undo()
		return "", none, err
	}
	res, err := member.JoinGroup(ctx, api.GroupJoin{Port: req.Port, Proto: proto, Subnet: req.Subnet, State: st})
	if err != nil {
		_ = gs.DB.RemoveGroupMember(context.WithoutCancel(ctx), id)
		undo()
		return "", none, err
	}
	// UDP and TCP on one port: trapdoor writes the timeout itself.
	if err := gs.editTemplate(ctx, g.Main, func(raw string) (string, error) { return addRemote(raw, remote, proto != "udp+tcp") }); err != nil {
		res.Warnings = append(res.Warnings, api.ConfigProblem{Message: "The server is in the group, but its address could not be added to the client template: " +
			err.Error() + ". Add the line \"" + remote + "\" on the Server page."})
	}
	gs.Kick()
	return id, res, nil
}

// handleRemoveGroupServer takes a server out of the group: it stops, its
// copy of the clients is deleted and its address leaves the template.
// ?force=1 also when it does not answer.
func (s *Server) handleRemoveGroupServer(w http.ResponseWriter, r *http.Request) {
	g, ok := s.groupByID(w, r)
	if !ok {
		return
	}
	i := slices.IndexFunc(g.Members, func(m store.GroupMember) bool { return m.Server == r.PathValue("member") })
	if i < 0 {
		httpx.WriteError(w, http.StatusNotFound, "no such server in the group")
		return
	}
	m, ctx := g.Members[i], r.Context()
	s.Groups.syncMu.Lock()
	defer s.Groups.syncMu.Unlock()
	c := s.Groups.Agent.Server(m.Server)
	if err := c.LeaveGroup(ctx); err != nil && r.URL.Query().Get("force") != "1" {
		s.agentError(w, err)
		return
	}
	if err := s.Groups.editTemplate(ctx, g.Main, func(raw string) (string, error) { return dropRemote(raw, m.Remote), nil }); err != nil {
		s.Log.Warn("group: the server's address is still in the client template", "server", m.Server, "err", err)
	}
	// The first server of a node stays there, not set up; an added one goes.
	if !firstServer(m.Server) {
		if err := c.RemoveServer(ctx); err != nil {
			s.Log.Warn("group: the server left the group but is still on its node", "server", m.Server, "err", err)
		}
	}
	if err := s.Groups.DB.RemoveGroupMember(ctx, m.Server); err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.forgetServer(ctx, m.Server)
	s.audit(r, "group.server.remove", g.Name+": "+m.Server)
	w.WriteHeader(http.StatusNoContent)
}
