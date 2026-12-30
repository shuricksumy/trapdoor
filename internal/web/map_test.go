package web

import (
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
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
	"github.com/shuricksumy/trapdoor/internal/auth"
	"github.com/shuricksumy/trapdoor/internal/geoip"
	"github.com/shuricksumy/trapdoor/internal/geoip/geoiptest"
	"github.com/shuricksumy/trapdoor/internal/history"
	"github.com/shuricksumy/trapdoor/internal/store"
)

// geoServer answers like DB-IP: one file per month.
type geoServer struct {
	files map[string][]byte // month → what is sent
	asked []string
}

func (g *geoServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	month := strings.TrimPrefix(r.URL.Path, "/")
	g.asked = append(g.asked, month)
	b, ok := g.files[month]
	if !ok {
		http.NotFound(w, r)
		return
	}
	_, _ = w.Write(b)
}

func zipped(b []byte) []byte {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	_, _ = zw.Write(b)
	_ = zw.Close()
	return buf.Bytes()
}

type mapEnv struct {
	*ownersEnv
	srv *Server
	geo *geoServer
	now time.Time
	dir string
}

func newMapEnv(t *testing.T) *mapEnv {
	e := &mapEnv{ownersEnv: newOwnersEnv(t), geo: &geoServer{files: map[string][]byte{}}, now: time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC),
		dir: filepath.Join(t.TempDir(), "geo")}
	ts := httptest.NewServer(e.geo)
	t.Cleanup(ts.Close)
	e.srv = New(Deps{Agent: e.agent, Stats: &history.Stats{DB: e.db}, Auth: auth.New(e.db, auth.Options{}), APIToken: "tok", Location: time.UTC,
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: func() time.Time { return e.now }, GeoDir: e.dir, GeoURL: ts.URL + "/%s"})
	t.Cleanup(func() { e.srv.geo.use(nil) })
	e.h = e.srv.Handler()
	return e
}

var testPlaces = zipped(geoiptest.Build(28, map[string]geoip.Place{
	"203.0.113.0/24":  {Lat: 53.35, Lon: -6.26, City: "Dublin", Country: "Ireland", Code: "IE"},
	"198.51.100.0/24": {Lat: 50.45, Lon: 30.52, City: "Kyiv", Country: "Ukraine", Code: "UA"},
}))

func (e *mapEnv) page() MapPage {
	e.t.Helper()
	return decode[MapPage](e.t, e.call(http.MethodGet, "/map", "", http.StatusOK))
}

// mapKeys: "name@place(source)", "*" online, "!" offline is a problem, "?" + why.
func mapKeys(list []MapClient) string {
	var out []string
	for _, c := range list {
		k := c.Name
		if c.Online {
			k += "*"
		} else if c.Expected {
			k += "!"
		}
		if c.Spot != nil {
			k += "@" + c.Spot.Place + "(" + c.Spot.Source + ")"
		}
		if c.Why != "" {
			k += "?" + c.Why
		}
		out = append(out, k)
	}
	return strings.Join(out, " ")
}

func TestMap(t *testing.T) {
	e := newMapEnv(t)
	ctx := context.Background()
	for _, n := range []string{"phone", "router", "camera", "lan", "never", "odd"} {
		if _, err := e.agent.Client.Server("wg0").AddPeer(ctx, api.NewPeer{Name: n}); err != nil {
			t.Fatal(err)
		}
	}
	at := e.now.Add(-time.Hour)
	on := func(name, from string) api.Session {
		return api.Session{Name: name, RealAddress: from, ConnectedSince: at}
	}
	e.agent.online["wg0"] = []api.Session{on("phone", "tcp4-server:203.0.113.7:4000"), on("lan", "192.168.1.5:4000"), on("odd", "192.0.2.1:4000")}
	for _, x := range []struct {
		from string
		at   int
	}{{"203.0.113.9:1", 100}, {"udp4:198.51.100.9:1", 200}} { // the last one counts
		if _, err := e.db.ExecContext(ctx, `INSERT INTO sessions (agent, name, client_id, real_address, connected_at, last_seen, disconnected_at)
			VALUES ('wg0', 'router', 1, ?, ?, ?, ?)`, x.from, x.at, x.at+50, x.at+50); err != nil {
			t.Fatal(err)
		}
	}
	cabin := decode[store.Owner](t, e.call(http.MethodPost, "/owners", `{"kind":"place","name":"Cabin"}`, http.StatusCreated))
	hall := decode[store.Device](t, e.call(http.MethodPost, "/devices", fmt.Sprintf(`{"name":"Hall router","owner_id":%d}`, cabin.ID), http.StatusCreated))
	e.call(http.MethodPost, fmt.Sprintf("/devices/%d/clients", hall.ID), `{"add":[{"server":"wg0","name":"router"}]}`, http.StatusNoContent)
	e.call(http.MethodPost, fmt.Sprintf("/owners/%d/clients", cabin.ID), `{"add":[{"server":"wg0","name":"camera"}]}`, http.StatusNoContent)

	// Without the database only what was set is on the map.
	p := e.page()
	if p.Geo.Enabled || mapKeys(p.Clients) != "" || mapKeys(p.Unplaced) != "lan*?local odd*?off phone*?off" {
		t.Errorf("off: %+v, %s, unplaced %s", p.Geo, mapKeys(p.Clients), mapKeys(p.Unplaced))
	}
	if len(p.Nodes) != 1 || p.Nodes[0].Spot != nil {
		t.Errorf("nodes %+v", p.Nodes)
	}

	e.geo.files["2026-12"] = testPlaces
	e.call(http.MethodPut, "/geo", `{"enabled":true}`, http.StatusOK)
	if err := e.srv.updateGeo(ctx); err != nil {
		t.Fatal(err)
	}
	p = e.page()
	if !p.Geo.Ready || mapKeys(p.Clients) != "router!@Kyiv, Ukraine(ip) phone*@Dublin, Ireland(ip)" || mapKeys(p.Unplaced) != "lan*?local odd*?unknown" {
		t.Errorf("on: %+v, %s, unplaced %s", p.Geo, mapKeys(p.Clients), mapKeys(p.Unplaced))
	}
	if c := p.Clients[0]; c.Device == nil || c.Device.Name != "Hall router" || c.Owner == nil || c.Owner.Kind != "place" || c.Server != "wg0" {
		t.Errorf("router: %+v", c)
	}

	// A place's location is for everything in it; a device's own one wins.
	loc := func(kind string, id int64, rest string, want int) {
		t.Helper()
		e.call(http.MethodPut, "/locations", fmt.Sprintf(`{"kind":%q,"item":"%d",%s}`, kind, id, rest), want)
	}
	loc("owner", cabin.ID, `"mode":"set","lat":49.84,"lon":24.03,"name":"Lviv"`, http.StatusNoContent)
	if got := mapKeys(e.page().Clients); got != "router!@Lviv(set) camera!@Lviv(set) phone*@Dublin, Ireland(ip)" {
		t.Error("place:", got)
	}
	loc("device", hall.ID, `"mode":"hidden"`, http.StatusNoContent)
	if got := mapKeys(e.page().Clients); got != "camera!@Lviv(set) phone*@Dublin, Ireland(ip)" {
		t.Error("hidden device:", got)
	}
	loc("device", hall.ID, `"mode":"ip"`, http.StatusNoContent)
	loc("owner", cabin.ID, `"mode":"ip"`, http.StatusNoContent)
	if got := mapKeys(e.page().Clients); got != "router!@Kyiv, Ukraine(ip) phone*@Dublin, Ireland(ip)" {
		t.Error("by IP again:", got)
	}

	e.call(http.MethodPut, "/locations", `{"kind":"node","item":"","mode":"set","lat":50.1,"lon":8.7,"name":"Frankfurt"}`, http.StatusNoContent)
	if n := e.page().Nodes[0]; n.Spot == nil || n.Spot.Place != "Frankfurt" {
		t.Errorf("node %+v", n)
	}
	for _, bad := range []string{`"mode":"set","lat":91,"lon":0`, `"mode":"set","lat":0,"lon":-181`, `"mode":"near"`, `"mode":"set","lat":1,"lon":1,"name":"a\nb"`} {
		loc("owner", cabin.ID, bad, http.StatusBadRequest)
	}
	loc("owner", 99, `"mode":"hidden"`, http.StatusNotFound)
	loc("device", 99, `"mode":"hidden"`, http.StatusNotFound)
	loc("node", 99, `"mode":"hidden"`, http.StatusNotFound)
	loc("client", 1, `"mode":"hidden"`, http.StatusBadRequest)

	// Deleted with its device or owner.
	loc("device", hall.ID, `"mode":"hidden"`, http.StatusNoContent)
	loc("owner", cabin.ID, `"mode":"hidden"`, http.StatusNoContent)
	e.call(http.MethodDelete, fmt.Sprintf("/devices/%d", hall.ID), "", http.StatusNoContent)
	e.call(http.MethodDelete, fmt.Sprintf("/owners/%d", cabin.ID), "", http.StatusNoContent)
	if list := decode[[]store.Location](t, e.call(http.MethodGet, "/locations", "", http.StatusOK)); len(list) != 1 || list[0].Kind != "node" {
		t.Errorf("left: %+v", list)
	}

	e.call(http.MethodPut, "/geo", `{"enabled":false}`, http.StatusOK)
	if _, err := os.Stat(filepath.Join(e.dir, geoFile)); !os.IsNotExist(err) {
		t.Error("the database is still there:", err)
	}
}

// OpenVPN 2.7 writes the protocol before the address.
func TestHost(t *testing.T) {
	for in, want := range map[string]string{"203.0.113.5:4711": "203.0.113.5", "udp4:203.0.113.5:4711": "203.0.113.5", "tcp4-server:203.0.113.5:4711": "203.0.113.5",
		"udp6:2001:db8::5:4711": "2001:db8::5", "[2001:db8::5]:4711": "2001:db8::5", "[::ffff:203.0.113.5]:1": "203.0.113.5", "": "", "somewhere": "somewhere"} {
		if got := host(in); got != want {
			t.Errorf("%s: %s", in, got)
		}
	}
}

func TestShareSpots(t *testing.T) {
	spot := &MapSpot{Place: "Frankfurt"}
	nodes := []MapNode{{Name: "main"}, {Name: "wg", Spot: spot}, {Name: "off", Hidden: true}, {Name: "vps"}, {Name: "old"}}
	shareSpots(nodes, []OwnedNode{{Machine: "a"}, {Machine: "a"}, {Machine: "a"}, {Machine: "b"}, {}})
	for i, want := range []*MapSpot{spot, spot, nil, nil, nil} {
		if nodes[i].Spot != want {
			t.Errorf("%s: %+v", nodes[i].Name, nodes[i].Spot)
		}
	}
}

func TestGeoUpdates(t *testing.T) {
	e := newMapEnv(t)
	ctx := context.Background()
	update := func(wantErr bool) GeoInfo {
		t.Helper()
		if err := e.srv.updateGeo(ctx); (err != nil) != wantErr {
			t.Fatal(err)
		}
		return decode[GeoInfo](t, e.call(http.MethodGet, "/geo", "", http.StatusOK))
	}
	if g := update(false); g.Enabled || len(e.geo.asked) != 0 {
		t.Fatalf("asked while off: %+v %v", g, e.geo.asked)
	}

	// A broken file is not used, and not asked for again right away.
	e.geo.files["2026-12"] = zipped([]byte("an error page"))
	e.call(http.MethodPut, "/geo", `{"enabled":true}`, http.StatusOK)
	if g := update(true); g.Ready || g.Error == "" {
		t.Errorf("broken: %+v", g)
	}
	update(false)
	if len(e.geo.asked) != 1 {
		t.Errorf("asked %v", e.geo.asked)
	}

	// Turning it on again tries at once; the month's file is not out yet.
	delete(e.geo.files, "2026-12")
	e.geo.files["2026-11"] = testPlaces
	e.call(http.MethodPut, "/geo", `{"enabled":true}`, http.StatusOK)
	if g := update(false); !g.Ready || g.Month != "2026-11" || g.Error != "" {
		t.Errorf("last month's: %+v", g)
	}

	// Out now, but only looked for after some hours.
	e.geo.files["2026-12"] = testPlaces
	if g := update(false); g.Month != "2026-11" {
		t.Errorf("too early: %+v", g)
	}
	e.now = e.now.Add(geoRetry)
	if g := update(false); g.Month != "2026-12" {
		t.Errorf("this month's: %+v", g)
	}
	n := len(e.geo.asked)
	e.srv.geo.use(nil) // a restart: the file is opened again, not downloaded
	if g := update(false); !g.Ready || len(e.geo.asked) != n {
		t.Errorf("after a restart: %+v, asked %v", g, e.geo.asked[n:])
	}
	files, _ := filepath.Glob(filepath.Join(e.dir, "*"))
	if len(files) != 1 {
		t.Errorf("files left: %v", files)
	}
}

func TestResolveNames(t *testing.T) {
	var c nameCache
	for name, want := range map[string]string{"203.0.113.5": "203.0.113.5", "192.168.1.1": "", "100.64.1.1": "", "::ffff:203.0.113.5": "203.0.113.5"} {
		ip, ok := c.resolve(context.Background(), name, time.Now())
		if ok != (want != "") || ok && ip.String() != want {
			t.Errorf("%s: %v %v", name, ip, ok)
		}
	}
	for in, want := range map[string]string{"vpn.example.com:51820": "vpn.example.com", "vpn.example.com": "vpn.example.com", "[2001:db8::1]:1": "2001:db8::1", "[2001:db8::1]": "2001:db8::1"} {
		if got := hostOf(in); got != want {
			t.Errorf("%s: %s", in, got)
		}
	}
}

// A certificate of another CA (smartcards): trapdoor has no client of that
// name, but it is connected.
func TestMapForeignClient(t *testing.T) {
	e := newMapEnv(t)
	ctx := context.Background()
	if _, err := e.agent.Client.Server("openvpn").IssueCert(ctx, api.IssueCertRequest{Name: "alice"}); err != nil {
		t.Fatal(err)
	}
	e.geo.files["2026-12"] = testPlaces
	e.call(http.MethodPut, "/geo", `{"enabled":true}`, http.StatusOK)
	if err := e.srv.updateGeo(ctx); err != nil {
		t.Fatal(err)
	}
	at := e.now.Add(-time.Hour)
	e.agent.online["openvpn"] = []api.Session{{Name: "alice", RealAddress: "203.0.113.7:4000", ConnectedSince: at},
		{Name: "Doe Jane", RealAddress: "198.51.100.7:4000", ConnectedSince: at}, {Name: "Doe John", RealAddress: "192.168.1.5:4000", ConnectedSince: at}}
	p := e.page()
	if got := mapKeys(p.Clients); got != "alice*@Dublin, Ireland(ip) Doe Jane*@Kyiv, Ukraine(ip)" {
		t.Error("on the map:", got)
	}
	if got := mapKeys(p.Unplaced); got != "Doe John*?local" {
		t.Error("not on the map:", got)
	}
	// Their history can be read.
	for _, path := range []string{"/history/client/Doe%20Jane", "/stats?name=Doe%20Jane", "/history/sessions?name=Doe%20Jane"} {
		e.call(http.MethodGet, "/servers/openvpn"+path, "", http.StatusOK)
	}
	e.call(http.MethodGet, "/servers/openvpn/stats?name=a%0Ab", "", http.StatusBadRequest)
	// They cannot be assigned: offline they would look deleted.
	owners := decode[OwnersPage](t, e.call(http.MethodGet, "/owners", "", http.StatusOK))
	if len(owners.Free) != 1 || owners.Free[0].Name != "alice" {
		t.Errorf("free %+v", owners.Free)
	}
	e.agent.online["openvpn"] = nil
	if p = e.page(); mapKeys(p.Clients)+mapKeys(p.Unplaced) != "" {
		t.Errorf("offline: %s, unplaced %s", mapKeys(p.Clients), mapKeys(p.Unplaced))
	}
}
