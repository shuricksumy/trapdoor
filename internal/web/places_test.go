package web

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/shuricksumy/trapdoor/internal/store"
)

func TestPlaces(t *testing.T) {
	e := newMapEnv(t)
	ctx := context.Background()
	page := func(q string) PlacesPage {
		t.Helper()
		return decode[PlacesPage](t, e.call(http.MethodGet, "/places?"+q, "", http.StatusOK))
	}
	id := 0
	add := func(name, from string, ago, long time.Duration, open bool) {
		t.Helper()
		id++
		start := e.now.Add(-ago).Unix()
		end := start + int64(long.Seconds())
		var gone any = end
		if open {
			gone = nil
		}
		if _, err := e.db.ExecContext(ctx, `INSERT INTO sessions (agent, name, client_id, real_address, connected_at, last_seen, disconnected_at)
			VALUES ('wg0', ?, ?, ?, ?, ?, ?)`, name, id, from, start, end, gone); err != nil {
			t.Fatal(err)
		}
	}
	const day = 24 * time.Hour
	add("phone", "udp4:203.0.113.7:4000", time.Hour, time.Hour, true)
	for i := range 7 {
		add("phone", fmt.Sprintf("198.51.100.%d:1", i+1), time.Duration(i+2)*day, time.Hour, false)
	}
	add("phone", "192.168.1.4:1", 3*day, time.Hour, false)
	add("phone", "192.0.2.1:1", 4*day, time.Hour, false)
	add("phone", "203.0.113.8:1", 60*day, time.Hour, false)
	add("router", "198.51.100.200:1", 30*time.Minute, 10*time.Minute, false)
	ann := decode[store.Owner](t, e.call(http.MethodPost, "/owners", `{"kind":"person","name":"Ann"}`, http.StatusCreated))
	dev := decode[store.Device](t, e.call(http.MethodPost, "/devices", fmt.Sprintf(`{"name":"Phone","owner_id":%d}`, ann.ID), http.StatusCreated))
	e.call(http.MethodPost, fmt.Sprintf("/devices/%d/clients", dev.ID), `{"add":[{"server":"wg0","name":"phone"}]}`, http.StatusNoContent)
	e.call(http.MethodPost, fmt.Sprintf("/owners/%d/clients", ann.ID), `{"add":[{"server":"wg0","name":"router"}]}`, http.StatusNoContent)

	if p := page("server=wg0&name=phone"); p.Geo.Enabled || len(p.Places) != 0 {
		t.Errorf("off: %+v", p)
	}
	e.geo.files["2026-12"] = testPlaces
	e.call(http.MethodPut, "/geo", `{"enabled":true}`, http.StatusOK)
	if err := e.srv.updateGeo(ctx); err != nil {
		t.Fatal(err)
	}

	p := page("server=wg0&name=phone")
	if len(p.Places) != 2 || p.Unplaced["local"] != 1 || p.Unplaced["unknown"] != 1 || len(p.Nodes) != 1 {
		t.Fatalf("phone: %+v", p)
	}
	d, k := p.Places[0], p.Places[1]
	if d.Spot.Place != "Dublin, Ireland" || !d.Online || d.Sessions != 1 || d.Seconds != 3600 || !slices.Equal(d.Hosts, []string{""}) || !slices.Equal(d.OnlineAt, []string{""}) {
		t.Errorf("Dublin: %+v", d)
	}
	if k.Spot.Place != "Kyiv, Ukraine" || k.Online || k.Sessions != 7 || len(k.Addresses) != 5 || k.More != 2 || k.Addresses[0] != "198.51.100.1" ||
		!k.First.Equal(e.now.Add(-8*day)) || !k.Last.Equal(e.now.Add(-2*day+time.Hour)) {
		t.Errorf("Kyiv: %+v", k)
	}
	if p := page("server=wg0&name=phone&days=0"); p.Places[0].Sessions != 2 {
		t.Errorf("ever: %+v", p.Places[0])
	}
	if p := page(fmt.Sprintf("device=%d", dev.ID)); len(p.Places) != 2 || p.Places[1].Sessions != 7 {
		t.Errorf("device: %+v", p.Places)
	}
	// Those on a person's devices are the person's too.
	if p := page(fmt.Sprintf("owner=%d", ann.ID)); len(p.Places) != 2 || p.Places[1].Sessions != 8 || len(p.Places[1].Clients) != 2 {
		t.Errorf("owner: %+v", p.Places)
	}
	if p := page("owner=999"); len(p.Places) != 0 || len(p.Nodes) != 0 {
		t.Errorf("nobody: %+v", p)
	}
	for _, q := range []string{"", "owner=1&device=1", "owner=x", "server=wg0", "owner=1&days=-1", "owner=1&days=x"} {
		e.call(http.MethodGet, "/places?"+q, "", http.StatusBadRequest)
	}
}
