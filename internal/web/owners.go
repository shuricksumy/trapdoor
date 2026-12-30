package web

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/shuricksumy/trapdoor/internal/api"
	"github.com/shuricksumy/trapdoor/internal/history"
	"github.com/shuricksumy/trapdoor/internal/httpx"
	"github.com/shuricksumy/trapdoor/internal/mail"
	"github.com/shuricksumy/trapdoor/internal/pki"
	"github.com/shuricksumy/trapdoor/internal/store"
)

// People and places: whom the clients of every server belong to. Only a
// layer in this database: certificates, peers and files know nothing of it.

const (
	maxOwnerName = 64
	maxPurpose   = 80
	maxAssign    = 1000 // clients in one request
	maxSend      = 20   // profiles in one email
)

// States of an OwnedClient.
const (
	clientOK      = "ok"
	clientEnded   = "ended"   // past its end date
	clientOff     = "off"     // revoked or disabled
	clientMissing = "missing" // its server does not have it (any more)
	clientUnknown = "unknown" // its server could not be asked
	clientForeign = "foreign" // connected, but its certificate is not from here
)

// OwnedClient is a client of any server, as People & places shows it.
type OwnedClient struct {
	store.ClientKey
	Label    string     `json:"label,omitempty"` // display name
	State    string     `json:"state"`
	Device   int64      `json:"device,omitempty"` // the device it is on
	Online   bool       `json:"online"`
	Since    *time.Time `json:"since,omitempty"`     // online since
	LastSeen *time.Time `json:"last_seen,omitempty"` // nil: never
	AlwaysOn bool       `json:"always_on,omitempty"`
	OwnKey   bool       `json:"own_key,omitempty"` // its private key is only on the device
	Email    string     `json:"email,omitempty"`
	Upload   int64      `json:"upload"` // this month
	Download int64      `json:"download"`

	// Tried: blocked, but the device tried to connect in the last day (OpenVPN).
	Tried *Tried `json:"tried,omitempty"`

	addr string // online from this address
}

// Tried is how often and from where a blocked client tried to connect.
type Tried struct {
	IP    string    `json:"ip"` // the last one's
	Count int       `json:"count"`
	Last  time.Time `json:"last"`
}

// OwnerView is a person or place with what belongs to it.
type OwnerView struct {
	store.Owner
	Clients []OwnedClient `json:"clients"` // also those of its devices
}

// DeviceView is a device with its connections.
type DeviceView struct {
	store.Device
	Clients []OwnedClient `json:"clients"`
}

// OwnedNode is a node, also one without servers.
type OwnedNode struct {
	Host        string `json:"host"` // "": the web UI's own
	Name        string `json:"name"`
	Machine     string `json:"machine,omitempty"`
	Description string `json:"description,omitempty"`
	Error       string `json:"error,omitempty"` // it does not answer
}

// OwnedServer is a server the clients are on.
type OwnedServer struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Type    string `json:"type"`
	Host    string `json:"host,omitempty"`
	Purpose string `json:"purpose,omitempty"`
	Stopped bool   `json:"stopped,omitempty"`
	Error   string `json:"error,omitempty"` // its clients could not be read
}

// OwnersPage is GET /api/v1/owners.
type OwnersPage struct {
	Nodes   []OwnedNode   `json:"nodes"`
	Servers []OwnedServer `json:"servers"`
	Owners  []OwnerView   `json:"owners"`
	Devices []DeviceView  `json:"devices"`
	Free    []OwnedClient `json:"free"` // clients on no device that belong to nobody

	// foreign: connected with a certificate of another CA, only for the map.
	// They cannot be told from deleted ones once they disconnect.
	foreign []OwnedClient
}

func (s *Server) registerOwnerRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/owners", s.handleOwners)
	mux.HandleFunc("POST /api/v1/owners", s.handleAddOwner)
	mux.HandleFunc("PUT /api/v1/owners/{id}", s.handleUpdateOwner)
	mux.HandleFunc("DELETE /api/v1/owners/{id}", s.handleRemoveOwner)
	mux.HandleFunc("POST /api/v1/owners/{id}/clients", s.handleAssign)
	mux.HandleFunc("POST /api/v1/owners/{id}/send", s.handleSendOwner)
	mux.HandleFunc("POST /api/v1/devices", s.handleAddDevice)
	mux.HandleFunc("PUT /api/v1/devices/{id}", s.handleUpdateDevice)
	mux.HandleFunc("DELETE /api/v1/devices/{id}", s.handleRemoveDevice)
	mux.HandleFunc("POST /api/v1/devices/{id}/clients", s.handleAssignDevice)
	mux.HandleFunc("POST /api/v1/devices/{id}/block", s.handleBlockDevice)
	mux.HandleFunc("GET /api/v1/node-descriptions", s.handleNodeInfos)
	mux.HandleFunc("PUT /api/v1/node-descriptions", s.handleSetNodeInfo)
	mux.HandleFunc("GET /api/v1/servers/{server}/owners", s.handleServerOwners)
	mux.HandleFunc("PUT /api/v1/servers/{server}/purpose", s.handleSetPurpose)
}

func (s *Server) handleOwners(w http.ResponseWriter, r *http.Request) {
	page, err := s.ownersPage(r.Context())
	if err != nil {
		s.agentError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, page)
}

// ownedNodes are the web UI's own node and the others.
func ownedNodes(info api.AgentInfo, descriptions map[string]string) []OwnedNode {
	out := []OwnedNode{{Name: cmp.Or(info.Node, "main"), Machine: info.Machine, Description: descriptions[""]}}
	for _, h := range info.Hosts {
		out = append(out, OwnedNode{Host: h.Name, Name: h.Name, Machine: h.Machine, Description: descriptions[h.Name], Error: h.Error})
	}
	return out
}

func (s *Server) ownersPage(ctx context.Context) (OwnersPage, error) {
	page := OwnersPage{Nodes: []OwnedNode{}, Servers: []OwnedServer{}, Owners: []OwnerView{}, Devices: []DeviceView{}, Free: []OwnedClient{}}
	db := s.Stats.DB
	info, err := s.Agent.Info(ctx)
	if err != nil {
		return page, err
	}
	owners, err := db.Owners(ctx)
	if err != nil {
		return page, err
	}
	devices, err := db.Devices(ctx)
	if err != nil {
		return page, err
	}
	of, err := db.Placements(ctx)
	if err != nil {
		return page, err
	}
	nodeInfos, err := db.NodeInfos(ctx)
	if err != nil {
		return page, err
	}
	page.Nodes = ownedNodes(info, nodeInfos)
	purposes, err := db.Purposes(ctx)
	if err != nil {
		return page, err
	}
	seen, err := db.LastSeen(ctx)
	if err != nil {
		return page, err
	}
	month, _, err := history.Preset("this_month", s.Now(), s.Location)
	if err != nil {
		return page, err
	}

	// Every server at once: a slow node does not hold up the others.
	lists := make([][]OwnedClient, len(info.Servers))
	errs := make([]error, len(info.Servers))
	var wg sync.WaitGroup
	for i, si := range info.Servers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			cctx, cancel := context.WithTimeout(ctx, hostInfoTimeout)
			defer cancel()
			lists[i], errs[i] = s.ownedClients(cctx, si)
		}()
	}
	wg.Wait()

	index := map[int64]int{}
	for i, o := range owners {
		index[o.ID] = i
		page.Owners = append(page.Owners, OwnerView{Owner: o, Clients: []OwnedClient{}})
	}
	deviceIndex := map[int64]int{}
	for i, d := range devices {
		deviceIndex[d.ID] = i
		page.Devices = append(page.Devices, DeviceView{Device: d, Clients: []OwnedClient{}})
	}
	add := func(c OwnedClient) {
		at := of[c.ClientKey]
		delete(of, c.ClientKey)
		c.Device = at.Device
		oi, owned := index[at.Owner]
		di, onDevice := deviceIndex[at.Device]
		if owned {
			page.Owners[oi].Clients = append(page.Owners[oi].Clients, c)
		}
		if onDevice {
			page.Devices[di].Clients = append(page.Devices[di].Clients, c)
		}
		if owned || onDevice {
			return
		}
		switch c.State {
		case clientUnknown, clientMissing:
		case clientForeign:
			page.foreign = append(page.foreign, c)
		default:
			page.Free = append(page.Free, c)
		}
	}
	readable := map[string]bool{}
	for i, si := range info.Servers {
		sv := OwnedServer{ID: si.ID, Name: cmp.Or(si.Name, si.ID), Type: si.Type, Host: si.Host, Purpose: purposes[si.ID], Stopped: si.Stopped}
		if errs[i] != nil {
			sv.Error = errs[i].Error()
		}
		page.Servers = append(page.Servers, sv)
		if errs[i] != nil {
			continue
		}
		readable[si.ID] = true
		infos, err := db.ClientInfos(ctx, si.ID)
		if err != nil {
			return page, err
		}
		emails, err := db.ClientEmails(ctx, si.ID)
		if err != nil {
			return page, err
		}
		usage, err := db.UsageInOut(ctx, si.ID, month.Unix())
		if err != nil {
			return page, err
		}
		var tries map[string]store.AttemptRow
		if si.Type == api.TypeOpenVPN {
			if tries, err = s.blockedTries(ctx, si.ID); err != nil {
				return page, err
			}
		}
		for _, c := range lists[i] {
			if a, ok := tries[c.Name]; ok && c.State == clientOff && !c.Online {
				c.Tried = &Tried{IP: a.IP, Count: a.Count, Last: a.Last}
			}
			c.AlwaysOn, c.Email = infos[c.Name].AlwaysOn, emails[c.Name]
			c.Upload, c.Download = usage[c.Name].In, usage[c.Name].Out
			if at, ok := seen[c.ClientKey]; ok {
				c.LastSeen = &at
			}
			add(c)
		}
	}
	// What is left belongs somewhere, but its server did not list it.
	for k := range of {
		c := OwnedClient{ClientKey: k, State: clientUnknown}
		if readable[k.Server] {
			c.State = clientMissing
		}
		if at, ok := seen[k]; ok {
			c.LastSeen = &at
		}
		add(c)
	}
	order := func(a, b OwnedClient) int {
		return cmp.Or(cmp.Compare(strings.ToLower(cmp.Or(a.Label, a.Name)), strings.ToLower(cmp.Or(b.Label, b.Name))), cmp.Compare(a.Server, b.Server))
	}
	slices.SortFunc(page.Free, order)
	slices.SortFunc(page.foreign, order)
	for i := range page.Owners {
		slices.SortFunc(page.Owners[i].Clients, order)
	}
	for i := range page.Devices {
		slices.SortFunc(page.Devices[i].Clients, order)
	}
	return page, nil
}

// ownedClients lists a server's clients: is each usable and online. With
// OpenVPN also those connected with a certificate that is not from here.
func (s *Server) ownedClients(ctx context.Context, si api.ServerInfo) ([]OwnedClient, error) {
	a := s.Agent.Server(si.ID)
	var out []OwnedClient
	client := func(name, label, state string) OwnedClient {
		return OwnedClient{ClientKey: store.ClientKey{Server: si.ID, Name: name}, Label: label, State: state}
	}
	if si.Type == api.TypeOpenVPN {
		var certs []api.Cert
		if si.PKIReady {
			var err error
			if certs, err = a.ListCerts(ctx); err != nil {
				return nil, err
			}
		}
		for _, c := range certs {
			if !c.Current || c.Kind == "server" {
				continue
			}
			state := clientOK
			switch {
			case c.Status == "revoked":
				state = clientOff
			case c.Status != "valid" || !s.Now().Before(c.NotAfter):
				state = clientEnded
			}
			out = append(out, client(c.Name, c.Notes, state))
		}
	} else {
		peers, err := a.Peers(ctx)
		if err != nil {
			return nil, err
		}
		for _, p := range peers {
			state := clientOK
			switch {
			case p.Disabled:
				state = clientOff
			case p.Expired:
				state = clientEnded
			}
			c := client(p.Name, p.Notes, state)
			c.OwnKey = p.OwnKey
			out = append(out, c)
		}
	}
	if si.Stopped {
		return out, nil
	}
	// Without the sessions (OpenVPN does not run) everyone is offline.
	live, err := a.Sessions(ctx)
	if err != nil {
		return out, nil
	}
	since, from := map[string]time.Time{}, map[string]string{}
	for _, x := range live.Sessions {
		if t, ok := since[x.Name]; !ok || x.ConnectedSince.Before(t) {
			since[x.Name], from[x.Name] = x.ConnectedSince, host(x.RealAddress)
		}
	}
	for i := range out {
		if t, ok := since[out[i].Name]; ok {
			out[i].Online, out[i].Since, out[i].addr = true, &t, from[out[i].Name]
			delete(since, out[i].Name)
		}
	}
	if si.Type == api.TypeOpenVPN {
		// Another CA, or the name comes from x509-username-field.
		for name, t := range since {
			c := client(name, "", clientForeign)
			c.Online, c.Since, c.addr = true, &t, from[name]
			out = append(out, c)
		}
	}
	return out, nil
}

// OwnerRef is whom a client belongs to, for the client lists; ID is 0 when
// it is on a device that belongs to nobody.
type OwnerRef struct {
	ID     int64      `json:"id"`
	Kind   string     `json:"kind"`
	Name   string     `json:"name"`
	Device *DeviceRef `json:"device,omitempty"`
}

// DeviceRef is the device a client is on.
type DeviceRef struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

func (s *Server) handleServerOwners(w http.ResponseWriter, r *http.Request) {
	owners, err := s.Stats.DB.Owners(r.Context())
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	devices, err := s.Stats.DB.Devices(r.Context())
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	of, err := s.Stats.DB.Placements(r.Context())
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	refs := map[int64]OwnerRef{}
	for _, o := range owners {
		refs[o.ID] = OwnerRef{ID: o.ID, Kind: o.Kind, Name: o.Name}
	}
	out := map[string]OwnerRef{}
	names := map[int64]string{}
	for _, d := range devices {
		names[d.ID] = d.Name
	}
	for k, at := range of {
		if k.Server != r.PathValue("server") {
			continue
		}
		ref := refs[at.Owner]
		if at.Device != 0 {
			ref.Device = &DeviceRef{ID: at.Device, Name: names[at.Device]}
		}
		out[k.Name] = ref
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

// ownerRequest creates or changes a person or place; nil keeps the value.
type ownerRequest struct {
	Kind  *string `json:"kind"`
	Name  *string `json:"name"`
	Email *string `json:"email"`
	Note  *string `json:"note"`
}

func (req ownerRequest) apply(o *store.Owner) error {
	if req.Kind != nil {
		o.Kind = *req.Kind
	}
	if o.Kind != store.OwnerPerson && o.Kind != store.OwnerPlace {
		return errors.New("kind: person or place")
	}
	if req.Name != nil {
		o.Name = strings.TrimSpace(*req.Name)
	}
	if err := oneLine("name", o.Name, maxOwnerName); err != nil {
		return err
	}
	if o.Name == "" {
		return errors.New("a name is needed")
	}
	if req.Email != nil {
		addr, err := oneAddress(*req.Email)
		if err != nil {
			return err
		}
		o.Email = addr
	}
	if req.Note != nil {
		o.Note = strings.TrimSpace(strings.ReplaceAll(*req.Note, "\r\n", "\n"))
	}
	if utf8.RuneCountInString(o.Note) > maxNote {
		return fmt.Errorf("a note has at most %d characters", maxNote)
	}
	return nil
}

func oneLine(what, v string, limit int) error {
	if utf8.RuneCountInString(v) > limit || strings.ContainsFunc(v, unicode.IsControl) {
		return fmt.Errorf("%s: one line, at most %d characters", what, limit)
	}
	return nil
}

func (s *Server) handleAddOwner(w http.ResponseWriter, r *http.Request) {
	var req ownerRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	o := store.Owner{CreatedAt: s.Now().UTC().Truncate(time.Second)}
	if err := req.apply(&o); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	id, err := s.Stats.DB.AddOwner(r.Context(), o)
	if err != nil {
		ownerSaveError(w, err)
		return
	}
	o.ID = id
	s.audit(r, "owner.add", o.Name)
	httpx.WriteJSON(w, http.StatusCreated, o)
}

func ownerSaveError(w http.ResponseWriter, err error) {
	status := http.StatusInternalServerError
	if errors.Is(err, store.ErrOwnerName) {
		status = http.StatusConflict
	}
	httpx.WriteError(w, status, err.Error())
}

// owner is the person or place in the URL; false: answered with an error.
func (s *Server) owner(w http.ResponseWriter, r *http.Request) (store.Owner, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "invalid id")
		return store.Owner{}, false
	}
	o, ok, err := s.Stats.DB.Owner(r.Context(), id)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return o, false
	}
	if !ok {
		httpx.WriteError(w, http.StatusNotFound, "no such person or place")
	}
	return o, ok
}

func (s *Server) handleUpdateOwner(w http.ResponseWriter, r *http.Request) {
	var req ownerRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	o, ok := s.owner(w, r)
	if !ok {
		return
	}
	if err := req.apply(&o); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.Stats.DB.UpdateOwner(r.Context(), o); err != nil {
		ownerSaveError(w, err)
		return
	}
	s.audit(r, "owner.update", o.Name)
	httpx.WriteJSON(w, http.StatusOK, o)
}

// handleRemoveOwner deletes the person or place only: its clients stay as
// they are and keep working.
func (s *Server) handleRemoveOwner(w http.ResponseWriter, r *http.Request) {
	o, ok := s.owner(w, r)
	if !ok {
		return
	}
	if err := s.Stats.DB.RemoveOwner(r.Context(), o.ID); err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.audit(r, "owner.remove", o.Name)
	w.WriteHeader(http.StatusNoContent)
}

// handleAssign gives clients to a person or place, or takes them away.
func (s *Server) handleAssign(w http.ResponseWriter, r *http.Request) {
	if o, ok := s.owner(w, r); ok {
		s.assign(w, r, "owner.clients", o.Name, o.ID, s.Stats.DB.AssignClients)
	}
}

// assign answers POST …/{id}/clients of an owner or a device.
func (s *Server) assign(w http.ResponseWriter, r *http.Request, action, name string, id int64,
	save func(ctx context.Context, id int64, add, remove []store.ClientKey, alwaysOn bool) error) {
	var req struct {
		Add      []store.ClientKey `json:"add"`
		Remove   []store.ClientKey `json:"remove"`
		AlwaysOn bool              `json:"always_on"` // mark the added ones always on
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if n := len(req.Add) + len(req.Remove); n == 0 || n > maxAssign {
		httpx.WriteError(w, http.StatusBadRequest, fmt.Sprintf("add or remove 1 to %d clients", maxAssign))
		return
	}
	if len(req.Add) > 0 {
		info, err := s.Agent.Info(r.Context())
		if err != nil {
			s.agentError(w, err)
			return
		}
		for _, k := range req.Add {
			if !slices.ContainsFunc(info.Servers, func(si api.ServerInfo) bool { return si.ID == k.Server }) {
				httpx.WriteError(w, http.StatusBadRequest, fmt.Sprintf("no server %q", k.Server))
				return
			}
			if !pki.ValidName(k.Name) {
				httpx.WriteError(w, http.StatusBadRequest, fmt.Sprintf("invalid client name %q", k.Name))
				return
			}
		}
	}
	if err := save(r.Context(), id, req.Add, req.Remove, req.AlwaysOn); err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	var what []string
	for _, k := range req.Add {
		what = append(what, "+"+k.Server+"/"+k.Name)
	}
	for _, k := range req.Remove {
		what = append(what, "-"+k.Server+"/"+k.Name)
	}
	if len(what) > 10 {
		what = append(what[:10], fmt.Sprintf("and %d more", len(what)-10))
	}
	s.audit(r, action, name+": "+strings.Join(what, " "))
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleSetPurpose(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Purpose string `json:"purpose"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	p := strings.TrimSpace(req.Purpose)
	if err := oneLine("purpose", p, maxPurpose); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	id := r.PathValue("server")
	info, err := s.Agent.Info(r.Context())
	if err != nil {
		s.agentError(w, err)
		return
	}
	if !slices.ContainsFunc(info.Servers, func(si api.ServerInfo) bool { return si.ID == id }) {
		httpx.WriteError(w, http.StatusNotFound, "no such server")
		return
	}
	if err := s.Stats.DB.SetPurpose(r.Context(), id, p); err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.audit(r, "server.purpose", p)
	httpx.WriteJSON(w, http.StatusOK, map[string]string{"purpose": p})
}

// handleSendOwner emails the chosen profiles and configs in one message.
func (s *Server) handleSendOwner(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email   string            `json:"email"` // also stored; empty = the stored one
		Clients []store.ClientKey `json:"clients"`
		Note    string            `json:"note"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	bad := func(msg string) { httpx.WriteError(w, http.StatusBadRequest, msg) }
	ctx := r.Context()
	o, ok := s.owner(w, r)
	if !ok {
		return
	}
	es, err := s.emailSettings(ctx)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	to, err := oneAddress(req.Email)
	switch {
	case !es.on():
		bad("set up email first (Account → Email)")
		return
	case err != nil:
		bad(err.Error())
		return
	case to == "" && o.Email == "":
		bad("no email address for " + o.Name)
		return
	case len(req.Clients) == 0 || len(req.Clients) > maxSend:
		bad(fmt.Sprintf("choose 1 to %d connections", maxSend))
		return
	}
	to = cmp.Or(to, o.Email)

	page, err := s.ownersPage(ctx)
	if err != nil {
		s.agentError(w, err)
		return
	}
	i := slices.IndexFunc(page.Owners, func(v OwnerView) bool { return v.ID == o.ID })
	if i < 0 {
		httpx.WriteError(w, http.StatusNotFound, "no such person or place")
		return
	}
	var files []sendFile
	used := map[string]bool{}
	for _, k := range req.Clients {
		j := slices.IndexFunc(page.Owners[i].Clients, func(c OwnedClient) bool { return c.ClientKey == k })
		if j < 0 {
			bad(fmt.Sprintf("%s does not belong to %s", k.Name, o.Name))
			return
		}
		c := page.Owners[i].Clients[j]
		if c.State != clientOK || c.OwnKey {
			why := "it cannot connect"
			if c.OwnKey {
				why = "its private key is only on the device"
			}
			bad(fmt.Sprintf("%s cannot be sent: %s", k.Name, why))
			return
		}
		sv := page.Servers[slices.IndexFunc(page.Servers, func(x OwnedServer) bool { return x.ID == k.Server })]
		f, err := accessFile(ctx, s.Agent.Server(k.Server), sv.Type, k.Name)
		if err != nil {
			s.agentError(w, err)
			return
		}
		// Two servers can have a client of the same name.
		ext := path.Ext(f.Name)
		for n := 2; used[strings.ToLower(f.Name)]; n++ {
			f.Name = fmt.Sprintf("%s-%d%s", k.Name, n, ext)
		}
		used[strings.ToLower(f.Name)] = true
		files = append(files, sendFile{file: f, server: sv, label: cmp.Or(c.Label, c.Name)})
	}
	msg := ownerMail(files, req.Note)
	msg.To = []string{to}
	if err := s.sendMail(ctx, es.Config, msg); err != nil {
		httpx.WriteError(w, http.StatusBadGateway, "not sent: "+err.Error())
		return
	}
	if to != o.Email {
		o.Email = to
		_ = s.Stats.DB.UpdateOwner(ctx, o)
	}
	names := make([]string, len(req.Clients))
	for i, k := range req.Clients {
		names[i] = k.Server + "/" + k.Name
	}
	s.audit(r, "owner.send", o.Name+": "+strings.Join(names, " ")+" → "+to)
	httpx.WriteJSON(w, http.StatusOK, map[string]string{"sent_to": to})
}

type sendFile struct {
	file   mail.Attachment
	server OwnedServer
	label  string
}

// ownerMail lists each connection with what it is for, then how to set up
// each app once.
func ownerMail(files []sendFile, note string) mail.Message {
	msg := mail.Message{Subject: "Your VPN connections"}
	var b strings.Builder
	if len(files) == 1 {
		msg.Subject = "Your VPN access: " + files[0].server.Name
		b.WriteString("Hello,\n\nhere is your VPN connection:\n\n")
	} else {
		fmt.Fprintf(&b, "Hello,\n\nhere are your %d VPN connections:\n\n", len(files))
	}
	var types []string
	first := map[string]string{} // type → a file to name in its steps
	for _, f := range files {
		msg.Attachments = append(msg.Attachments, f.file)
		fmt.Fprintf(&b, "- %s: %s, %s (%s)", f.file.Name, f.label, f.server.Name, typeName(f.server.Type))
		if f.server.Purpose != "" {
			b.WriteString("\n  For: " + f.server.Purpose)
		}
		b.WriteString("\n")
		if first[f.server.Type] == "" {
			types = append(types, f.server.Type)
			first[f.server.Type] = f.file.Name
		}
	}
	for _, t := range types {
		fmt.Fprintf(&b, "\n%s\n1. Install %s.\n2. ", typeName(t), appLinks[t])
		n := 0
		for _, f := range files {
			if f.server.Type == t {
				n++
			}
		}
		if n == 1 {
			b.WriteString(openSteps(t, first[t]))
		} else {
			b.WriteString("Import each attached " + path.Ext(first[t]) + " file listed above in the app.")
		}
		b.WriteString("\n3. Connect.\n")
	}
	if n := strings.TrimSpace(note); n != "" {
		b.WriteString("\n" + n + "\n")
	}
	b.WriteString("\nThe attached files are your personal keys: keep them private, do not forward them, and delete this email once everything works.\n")
	msg.Text = b.String()
	return msg
}
