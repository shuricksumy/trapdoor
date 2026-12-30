package web

import (
	"cmp"
	"context"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/shuricksumy/trapdoor/internal/api"
	"github.com/shuricksumy/trapdoor/internal/geoip"
	"github.com/shuricksumy/trapdoor/internal/httpx"
	"github.com/shuricksumy/trapdoor/internal/store"
)

// The map: where nodes and clients are. A location an admin set wins (the
// device's, then its person's or place's); otherwise the client's address is
// looked up (geo.go), for an offline client the last one.

const (
	maxLocationName = 64
	resolveTimeout  = 2 * time.Second
	resolveEvery    = time.Hour
)

// MapSpot is a position; Place says it in words.
type MapSpot struct {
	Lat    float64 `json:"lat"`
	Lon    float64 `json:"lon"`
	Place  string  `json:"place,omitempty"`
	Source string  `json:"source"` // ip | set
}

// MapNode is a node; Spot is nil when it is not known where it is.
type MapNode struct {
	Host        string   `json:"host"`
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	Error       string   `json:"error,omitempty"`
	Hidden      bool     `json:"hidden,omitempty"`
	Spot        *MapSpot `json:"spot,omitempty"`
}

// MapRef names a device, person or place.
type MapRef struct {
	ID   int64  `json:"id"`
	Kind string `json:"kind,omitempty"` // person | place
	Name string `json:"name"`
}

// Why a client that is online is not on the map.
const (
	unplacedLocal   = "local"   // an address of a private network
	unplacedUnknown = "unknown" // the database does not know the address
	unplacedOff     = "off"     // there is no database
)

// MapClient is a client on the map, or (Why) one that is online or tries to
// connect from elsewhere.
type MapClient struct {
	store.ClientKey
	Label    string     `json:"label,omitempty"`
	Host     string     `json:"host"` // its server's node
	Device   *MapRef    `json:"device,omitempty"`
	Owner    *MapRef    `json:"owner,omitempty"`
	Online   bool       `json:"online"`
	Expected bool       `json:"expected"` // offline is a problem: always on, or in a place
	Since    *time.Time `json:"since,omitempty"`
	LastSeen *time.Time `json:"last_seen,omitempty"`
	Spot     *MapSpot   `json:"spot,omitempty"`
	Why      string     `json:"why,omitempty"`
	// Tried: blocked, and Spot is where it tried to connect from.
	Tried *Tried `json:"tried,omitempty"`
}

// MapPage is GET /api/v1/map.
type MapPage struct {
	Geo      GeoInfo     `json:"geo"`
	Nodes    []MapNode   `json:"nodes"`
	Clients  []MapClient `json:"clients"`
	Unplaced []MapClient `json:"unplaced"`
}

func (s *Server) registerMapRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/map", s.handleMap)
	mux.HandleFunc("GET /api/v1/places", s.handlePlaces)
	mux.HandleFunc("GET /api/v1/geo", s.handleGeo)
	mux.HandleFunc("PUT /api/v1/geo", s.handleSetGeo)
	mux.HandleFunc("GET /api/v1/locations", s.handleLocations)
	mux.HandleFunc("PUT /api/v1/locations", s.handleSetLocation)
}

func (s *Server) handleMap(w http.ResponseWriter, r *http.Request) {
	page, err := s.mapPage(r.Context())
	if err != nil {
		s.agentError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, page)
}

type locationKey struct{ kind, item string }

func (s *Server) mapPage(ctx context.Context) (MapPage, error) {
	page := MapPage{Nodes: []MapNode{}, Clients: []MapClient{}, Unplaced: []MapClient{}}
	owned, err := s.ownersPage(ctx)
	if err != nil {
		return page, err
	}
	if page.Geo, err = s.geoInfo(ctx); err != nil {
		return page, err
	}
	set, err := s.locations(ctx)
	if err != nil {
		return page, err
	}
	last, err := s.Stats.DB.LastAddresses(ctx)
	if err != nil {
		return page, err
	}
	page.Nodes = s.mapNodes(ctx, owned.Nodes, set, page.Geo.Ready)

	hosts := map[string]string{}
	for _, sv := range owned.Servers {
		hosts[sv.ID] = sv.Host
	}
	add := func(c OwnedClient, d *DeviceView, o *OwnerView) {
		m := MapClient{ClientKey: c.ClientKey, Label: c.Label, Host: hosts[c.Server], Online: c.Online, Expected: c.AlwaysOn, Since: c.Since, LastSeen: c.LastSeen}
		var at []locationKey
		if d != nil {
			m.Device = &MapRef{ID: d.ID, Name: d.Name}
			at = append(at, locationKey{store.LocationDevice, strconv.FormatInt(d.ID, 10)})
		}
		if o != nil {
			m.Owner = &MapRef{ID: o.ID, Kind: o.Kind, Name: o.Name}
			m.Expected = m.Expected || o.Kind == store.OwnerPlace
			at = append(at, locationKey{store.LocationOwner, strconv.FormatInt(o.ID, 10)})
		}
		if c.Tried != nil {
			// Where it is now, not where it belongs.
			m.Tried, m.Expected, m.Why = c.Tried, false, unplacedUnknown
			if ip, err := netip.ParseAddr(c.Tried.IP); err == nil {
				m.Spot, m.Why = s.ipSpot(ip)
			}
			if m.Spot != nil {
				page.Clients = append(page.Clients, m)
			} else {
				page.Unplaced = append(page.Unplaced, m)
			}
			return
		}
		if !c.Online && c.State != clientOK {
			return // revoked, ended, or its server does not answer
		}
		for _, k := range at {
			if l, ok := set[k]; ok {
				hidden, spot := setSpot(l)
				if m.Spot = spot; !hidden {
					page.Clients = append(page.Clients, m)
				}
				return
			}
		}
		from := c.addr
		if !c.Online {
			from = host(last[c.ClientKey])
		}
		if ip, err := netip.ParseAddr(from); err != nil {
			m.Why = unplacedUnknown
		} else {
			m.Spot, m.Why = s.ipSpot(ip)
		}
		switch {
		case m.Spot != nil:
			page.Clients = append(page.Clients, m)
		case c.Online:
			page.Unplaced = append(page.Unplaced, m)
		}
	}
	owners := map[int64]*OwnerView{}
	for i := range owned.Owners {
		owners[owned.Owners[i].ID] = &owned.Owners[i]
	}
	for i := range owned.Devices {
		d := &owned.Devices[i]
		for _, c := range d.Clients {
			add(c, d, owners[d.OwnerID])
		}
	}
	for i := range owned.Owners {
		for _, c := range owned.Owners[i].Clients {
			if c.Device == 0 {
				add(c, nil, &owned.Owners[i])
			}
		}
	}
	for _, c := range slices.Concat(owned.Free, owned.foreign) {
		add(c, nil, nil)
	}
	return page, nil
}

// locations are the ones admins set.
func (s *Server) locations(ctx context.Context) (map[locationKey]store.Location, error) {
	list, err := s.Stats.DB.Locations(ctx)
	set := map[locationKey]store.Location{}
	for _, l := range list {
		set[locationKey{l.Kind, l.Item}] = l
	}
	return set, err
}

// mapNodes says where the nodes are.
func (s *Server) mapNodes(ctx context.Context, nodes []OwnedNode, set map[locationKey]store.Location, ready bool) []MapNode {
	out := []MapNode{}
	guesses := s.nodeAddresses(ctx, set, ready)
	for _, n := range nodes {
		m := MapNode{Host: n.Host, Name: n.Name, Description: n.Description, Error: n.Error}
		if l, ok := set[locationKey{store.LocationNode, n.Host}]; ok {
			m.Hidden, m.Spot = setSpot(l)
		} else if ip, ok := guesses[n.Host]; ok {
			m.Spot, _ = s.ipSpot(ip)
		}
		out = append(out, m)
	}
	shareSpots(out, nodes)
	return out
}

// shareSpots puts nodes on the map that are on the same machine as one that
// is there: an OpenVPN node has no name its address could be found by.
func shareSpots(nodes []MapNode, owned []OwnedNode) {
	at := map[string]*MapSpot{}
	for i, n := range nodes {
		if m := owned[i].Machine; m != "" && n.Spot != nil && at[m] == nil {
			at[m] = n.Spot
		}
	}
	for i := range nodes {
		if n := &nodes[i]; n.Spot == nil && !n.Hidden {
			n.Spot = at[owned[i].Machine]
		}
	}
}

// setSpot is a location an admin set, or that it stays off the map.
func setSpot(l store.Location) (hidden bool, spot *MapSpot) {
	if l.Mode == store.LocationHidden {
		return true, nil
	}
	return false, &MapSpot{Lat: l.Lat, Lon: l.Lon, Place: l.Name, Source: "set"}
}

// sharedNet is for carriers' NAT (RFC 6598); Tailscale uses it too.
var sharedNet = netip.MustParsePrefix("100.64.0.0/10")

// ipSpot looks an address up; without a spot it says why.
func (s *Server) ipSpot(ip netip.Addr) (*MapSpot, string) {
	ip = ip.Unmap().WithZone("")
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || sharedNet.Contains(ip) {
		return nil, unplacedLocal
	}
	s.geo.mu.RLock()
	ready := s.geo.db != nil
	s.geo.mu.RUnlock()
	if !ready {
		return nil, unplacedOff
	}
	p, ok := s.geo.find(ip)
	if !ok {
		return nil, unplacedUnknown
	}
	return &MapSpot{Lat: p.Lat, Lon: p.Lon, Place: placeName(p), Source: "ip"}, ""
}

func placeName(p geoip.Place) string {
	city, _, _ := strings.Cut(p.City, " (") // Amsterdam (Amsterdam-Centrum)
	if city == "" || city == p.Country {
		return p.Country
	}
	return strings.TrimSuffix(city+", "+p.Country, ", ")
}

// nodeAddresses finds the public address of each node without a location: of
// the name its WireGuard clients connect to, or that this web UI reaches it by.
func (s *Server) nodeAddresses(ctx context.Context, set map[locationKey]store.Location, ready bool) map[string]netip.Addr {
	out := map[string]netip.Addr{}
	info, err := s.Agent.Info(ctx)
	if err != nil || !ready {
		return out
	}
	names := map[string][]string{}
	for _, sv := range info.Servers {
		if sv.Endpoint != "" {
			names[sv.Host] = append(names[sv.Host], hostOf(sv.Endpoint))
		}
	}
	for _, h := range info.Hosts {
		if u, err := url.Parse(h.URL); err == nil && u.Hostname() != "" {
			names[h.Name] = append(names[h.Name], u.Hostname())
		}
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	for node, list := range names {
		if _, ok := set[locationKey{store.LocationNode, node}]; ok {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			for _, name := range slices.Compact(list) {
				if ip, ok := s.geo.names.resolve(ctx, name, s.Now()); ok {
					mu.Lock()
					out[node] = ip
					mu.Unlock()
					return
				}
			}
		}()
	}
	wg.Wait()
	return out
}

func hostOf(endpoint string) string {
	if h, _, err := net.SplitHostPort(endpoint); err == nil {
		return h
	}
	return strings.Trim(endpoint, "[]")
}

// nameCache keeps resolved names (also those without a public address) for
// a while, so the map does not ask DNS each time.
type nameCache struct {
	mu   sync.Mutex
	seen map[string]resolved
}

type resolved struct {
	ip netip.Addr
	at time.Time
}

// resolve returns a name's first public address.
func (c *nameCache) resolve(ctx context.Context, name string, now time.Time) (netip.Addr, bool) {
	public := func(ip netip.Addr) bool { return ip.IsGlobalUnicast() && !ip.IsPrivate() && !sharedNet.Contains(ip) }
	if ip, err := netip.ParseAddr(name); err == nil {
		return ip.Unmap(), public(ip.Unmap())
	}
	c.mu.Lock()
	r, ok := c.seen[name]
	c.mu.Unlock()
	if age := now.Sub(r.at); !ok || age < 0 || age > resolveEvery {
		ctx, cancel := context.WithTimeout(ctx, resolveTimeout)
		defer cancel()
		r = resolved{at: now}
		ips, _ := net.DefaultResolver.LookupNetIP(ctx, "ip", name)
		for _, ip := range ips {
			if ip = ip.Unmap(); public(ip) {
				r.ip = ip
				break
			}
		}
		c.mu.Lock()
		if c.seen == nil || len(c.seen) > 1000 {
			c.seen = map[string]resolved{}
		}
		c.seen[name] = r
		c.mu.Unlock()
	}
	return r.ip, r.ip.IsValid()
}

func (s *Server) handleLocations(w http.ResponseWriter, r *http.Request) {
	list, err := s.Stats.DB.Locations(r.Context())
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	httpx.WriteJSON(w, http.StatusOK, list)
}

// handleSetLocation puts a node, person, place or device on the map: at
// coordinates (mode "set"), nowhere ("hidden"), or by IP address ("ip").
func (s *Server) handleSetLocation(w http.ResponseWriter, r *http.Request) {
	var l store.Location
	if !decodeJSON(w, r, &l) {
		return
	}
	ctx, db := r.Context(), s.Stats.DB
	l.Name = strings.TrimSpace(l.Name)
	if err := oneLine("name", l.Name, maxLocationName); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	switch l.Mode {
	case store.LocationSet:
		if !geoip.Valid(l.Lat, l.Lon) {
			httpx.WriteError(w, http.StatusBadRequest, "the latitude must be from -90 to 90 and the longitude from -180 to 180")
			return
		}
	case store.LocationHidden:
		l.Lat, l.Lon, l.Name = 0, 0, ""
	case "ip":
		l = store.Location{Kind: l.Kind, Item: l.Item}
	default:
		httpx.WriteError(w, http.StatusBadRequest, "mode must be ip, set or hidden")
		return
	}

	var name string
	var found bool
	var err error
	id, idErr := strconv.ParseInt(l.Item, 10, 64)
	switch l.Kind {
	case store.LocationNode:
		var info api.AgentInfo
		if info, err = s.Agent.Info(ctx); err != nil {
			s.agentError(w, err)
			return
		}
		name = cmp.Or(l.Item, info.Node, "main")
		found = l.Item == "" || slices.ContainsFunc(info.Hosts, func(h api.HostStatus) bool { return h.Name == l.Item })
	case store.LocationOwner:
		if idErr == nil {
			var o store.Owner
			o, found, err = db.Owner(ctx, id)
			name, l.Item = o.Name, strconv.FormatInt(id, 10)
		}
	case store.LocationDevice:
		if idErr == nil {
			var d store.Device
			d, found, err = db.Device(ctx, id)
			name, l.Item = d.Name, strconv.FormatInt(id, 10)
		}
	default:
		httpx.WriteError(w, http.StatusBadRequest, "kind must be node, owner or device")
		return
	}
	if err == nil && !found {
		httpx.WriteError(w, http.StatusNotFound, "no such "+l.Kind)
		return
	}
	if err == nil {
		err = db.SetLocation(ctx, l)
	}
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.audit(r, "location.set", l.Kind+" "+name+": "+cmp.Or(l.Mode, "by IP address"))
	w.WriteHeader(http.StatusNoContent)
}
