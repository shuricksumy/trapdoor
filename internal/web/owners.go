package web

import (
	"cmp"
	"context"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/shuricksumy/trapdoor/internal/api"
	"github.com/shuricksumy/trapdoor/internal/history"
	"github.com/shuricksumy/trapdoor/internal/httpx"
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
