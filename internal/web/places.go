package web

import (
	"cmp"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"time"

	"github.com/shuricksumy/trapdoor/internal/history"
	"github.com/shuricksumy/trapdoor/internal/httpx"
	"github.com/shuricksumy/trapdoor/internal/store"
)

// maxPlaceAddresses is how many addresses are listed per place.
const maxPlaceAddresses = 5

// PlaceVisit is a place clients were connected from.
type PlaceVisit struct {
	Spot      MapSpot           `json:"spot"`
	Hosts     []string          `json:"hosts"`   // the nodes they were connected to
	Clients   []store.ClientKey `json:"clients"` // the latest first
	Addresses []string          `json:"addresses"`
	More      int               `json:"more_addresses,omitempty"` // not listed
	Sessions  int               `json:"sessions"`
	Seconds   int64             `json:"seconds"` // connected from there, all clients together
	First     time.Time         `json:"first"`
	Last      time.Time         `json:"last"`
	Online    bool              `json:"online"`                 // now
	OnlineAt  []string          `json:"online_hosts,omitempty"` // the nodes it is connected to now
}

// PlacesPage is GET /api/v1/places.
type PlacesPage struct {
	Geo    GeoInfo      `json:"geo"`
	Nodes  []MapNode    `json:"nodes"`  // those the clients were connected to
	Places []PlaceVisit `json:"places"` // the latest first
	// Unplaced: connections from addresses that are nowhere on the map, by reason.
	Unplaced map[string]int `json:"unplaced"`
}

// handlePlaces says where one client (server, name), or those of a person or
// place (owner) or of a device, were connected from in the last days (0: ever).
func (s *Server) handlePlaces(w http.ResponseWriter, r *http.Request) {
	ctx, q, db := r.Context(), r.URL.Query(), s.Stats.DB
	bad := func(msg string) { httpx.WriteError(w, http.StatusBadRequest, msg) }
	fail := func(err error) { httpx.WriteError(w, http.StatusInternalServerError, err.Error()) }
	days, err := strconv.Atoi(cmp.Or(q.Get("days"), "30"))
	if err != nil || days < 0 || days > 36500 {
		bad("days must be a number from 0 (ever)")
		return
	}
	var clients []store.ClientKey
	if name := q.Get("name"); name != "" && q.Get("server") != "" {
		clients = append(clients, store.ClientKey{Server: q.Get("server"), Name: name})
	} else {
		owner, err1 := strconv.ParseInt(cmp.Or(q.Get("owner"), "0"), 10, 64)
		device, err2 := strconv.ParseInt(cmp.Or(q.Get("device"), "0"), 10, 64)
		if err1 != nil || err2 != nil || (owner > 0) == (device > 0) {
			bad("say which: server and name, owner, or device")
			return
		}
		of, err := db.Placements(ctx)
		if err != nil {
			fail(err)
			return
		}
		for k, at := range of {
			if (owner > 0 && at.Owner == owner) || (device > 0 && at.Device == device) {
				clients = append(clients, k)
			}
		}
		slices.SortFunc(clients, func(a, b store.ClientKey) int {
			return cmp.Or(cmp.Compare(a.Server, b.Server), cmp.Compare(a.Name, b.Name))
		})
	}

	page := PlacesPage{Nodes: []MapNode{}, Places: []PlaceVisit{}, Unplaced: map[string]int{}}
	if page.Geo, err = s.geoInfo(ctx); err != nil {
		fail(err)
		return
	}
	if !page.Geo.Ready {
		httpx.WriteJSON(w, http.StatusOK, page)
		return
	}
	info, err := s.Agent.Info(ctx)
	if err != nil {
		s.agentError(w, err)
		return
	}
	hosts := map[string]string{}
	for _, si := range info.Servers {
		hosts[si.ID] = si.Host
	}
	set, err := s.locations(ctx)
	if err != nil {
		fail(err)
		return
	}
	var since time.Time
	if days > 0 {
		since = s.Now().AddDate(0, 0, -days)
	}
	list, err := history.Stays(ctx, db, clients, since)
	if err != nil {
		fail(err)
		return
	}

	index := map[string]int{}
	used := map[string]bool{}
	for _, x := range list {
		spot, why := (*MapSpot)(nil), unplacedUnknown
		if ip, err := netip.ParseAddr(x.IP); err == nil {
			spot, why = s.ipSpot(ip)
		}
		if spot == nil {
			page.Unplaced[why] += x.Sessions
			continue
		}
		// Districts of one city are one place; without a name the position is.
		key := cmp.Or(spot.Place, strconv.FormatFloat(spot.Lat, 'f', 1, 64)+","+strconv.FormatFloat(spot.Lon, 'f', 1, 64))
		i, ok := index[key]
		if !ok {
			i = len(page.Places)
			index[key] = i
			page.Places = append(page.Places, PlaceVisit{Spot: *spot, Hosts: []string{}, Addresses: []string{}, First: x.First, Last: x.Last})
		}
		p := &page.Places[i]
		if h, ok := hosts[x.Client.Server]; ok {
			used[h] = true
			if !slices.Contains(p.Hosts, h) {
				p.Hosts = append(p.Hosts, h)
			}
			if x.Online && !slices.Contains(p.OnlineAt, h) {
				p.OnlineAt = append(p.OnlineAt, h)
			}
		}
		if !slices.Contains(p.Clients, x.Client) {
			p.Clients = append(p.Clients, x.Client)
		}
		if !slices.Contains(p.Addresses, x.IP) {
			p.Addresses = append(p.Addresses, x.IP)
		}
		p.Sessions += x.Sessions
		p.Seconds += x.Seconds
		p.Online = p.Online || x.Online
		if x.First.Before(p.First) {
			p.First = x.First
		}
		if x.Last.After(p.Last) {
			p.Last = x.Last
		}
	}
	for i := range page.Places {
		if p := &page.Places[i]; len(p.Addresses) > maxPlaceAddresses {
			p.More = len(p.Addresses) - maxPlaceAddresses
			p.Addresses = p.Addresses[:maxPlaceAddresses]
		}
	}
	for _, n := range s.mapNodes(ctx, ownedNodes(info, nil), set, true) {
		if used[n.Host] {
			page.Nodes = append(page.Nodes, n)
		}
	}
	httpx.WriteJSON(w, http.StatusOK, page)
}
