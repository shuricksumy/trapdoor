package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/shuricksumy/trapdoor/internal/api"
	"github.com/shuricksumy/trapdoor/internal/store"
)

func TestBlockDevice(t *testing.T) {
	e := newOwnersEnv(t)
	for _, n := range []string{"phone", "laptop"} {
		e.call(http.MethodPost, "/servers/openvpn/certs", `{"name":"`+n+`"}`, http.StatusCreated)
		e.call(http.MethodPost, "/servers/wg0/peers", `{"name":"`+n+`"}`, http.StatusCreated)
	}
	e.call(http.MethodPost, "/servers/wg1/peers", `{"name":"phone"}`, http.StatusCreated)
	d := decode[store.Device](t, e.call(http.MethodPost, "/devices", `{"name":"Phone"}`, http.StatusCreated))
	at := fmt.Sprintf("/devices/%d", d.ID)
	block := func() string {
		t.Helper()
		var out []string
		got := decode[struct{ Results []BlockResult }](t, e.call(http.MethodPost, at+"/block", "", http.StatusOK))
		for _, x := range got.Results {
			out = append(out, fmt.Sprintf("%s/%s blocked=%t already=%t %s", x.Server, x.Name, x.Blocked, x.Already, x.Error))
		}
		return strings.Join(out, "\n")
	}
	states := func() string { t.Helper(); return ownedKeys(e.page().Devices[0].Clients) }

	e.call(http.MethodPost, at+"/block", "", http.StatusConflict) // nothing on it
	e.call(http.MethodPost, "/devices/999/block", "", http.StatusNotFound)
	e.call(http.MethodPost, at+"/clients", `{"add":[{"server":"openvpn","name":"phone"},{"server":"wg0","name":"phone"},{"server":"wg1","name":"phone"}]}`, http.StatusNoContent)
	// A client deleted behind trapdoor's back and one on a node that is gone.
	if err := e.db.AssignToDevice(context.Background(), d.ID, []store.ClientKey{{Server: "wg0", Name: "gone"}, {Server: "vps.wg0", Name: "phone"}}, nil, false); err != nil {
		t.Fatal(err)
	}

	// One server does not answer, another cannot disconnect: both are said.
	e.agent.down = "wg1"
	e.agent.kill = func(server, name string) error { return errors.New("OpenVPN does not answer") }
	want := `openvpn/phone blocked=true already=false OpenVPN does not answer
vps.wg0/phone blocked=false already=false its node does not answer
wg0/phone blocked=true already=false 
wg1/phone blocked=false already=false no answer`
	if got := block(); got != want {
		t.Errorf("first:\n%s\nwant:\n%s", got, want)
	}

	// Again with everything up: the rest is blocked, also when emergency
	// access let the revoked one in.
	e.agent.down, e.agent.kill, e.agent.em = "", nil, &api.Emergency{Client: "phone"}
	want = `openvpn/phone blocked=true already=true 
vps.wg0/phone blocked=false already=false its node does not answer
wg0/phone blocked=true already=true 
wg1/phone blocked=true already=false `
	if got := block(); got != want {
		t.Errorf("second:\n%s\nwant:\n%s", got, want)
	}
	if e.agent.em != nil {
		t.Error("emergency access is still on")
	}
	if got := states(); got != "wg0/gone:missing openvpn/phone:off vps.wg0/phone:unknown wg0/phone:off wg1/phone:off" {
		t.Errorf("states: %s", got)
	}
	// Other clients of the same servers are left alone.
	if got := ownedKeys(e.page().Free); got != "openvpn/laptop:ok wg0/laptop:ok" {
		t.Errorf("the laptop: %s", got)
	}
	// Emergency access for another client stays on.
	e.agent.em = &api.Emergency{Client: "laptop"}
	block()
	if e.agent.em == nil {
		t.Error("ended the laptop's emergency access")
	}

	// Each is unblocked on its own.
	e.call(http.MethodPut, "/servers/wg0/peers/phone", `{"disabled":false}`, http.StatusOK)
	e.call(http.MethodPost, "/servers/openvpn/certs/phone/unrevoke", "", http.StatusOK)
	if got := states(); got != "wg0/gone:missing openvpn/phone:ok vps.wg0/phone:unknown wg0/phone:ok wg1/phone:off" {
		t.Errorf("unblocked: %s", got)
	}

	var log []string
	for _, x := range decode[AuditPage](t, e.call(http.MethodGet, "/audit", "", http.StatusOK)).Entries {
		if strings.HasSuffix(x.Action, "block") || strings.HasSuffix(x.Action, "revoke") || strings.HasSuffix(x.Action, "able") {
			log = append(log, strings.TrimSpace(x.Action+" "+x.Server+" "+x.Target))
		}
	}
	all := strings.Join(log, "\n")
	for _, w := range []string{"device.block  Phone (2 of 4 connections)", "device.block  Phone (3 of 4 connections)", "cert.revoke openvpn phone", "peer.disable wg0 phone", "peer.disable wg1 phone", "peer.enable wg0 phone"} {
		if !strings.Contains(all, w) {
			t.Errorf("audit log lacks %q:\n%s", w, all)
		}
	}
	if strings.Count(all, "cert.revoke openvpn phone") != 1 {
		t.Errorf("a client blocked before is logged again:\n%s", all)
	}
}

// A blocked device that tries to connect is on the map where it tried from.
func TestBlockedTries(t *testing.T) {
	e := newMapEnv(t)
	ctx := context.Background()
	for _, n := range []string{"phone", "laptop", "ok", "lan"} {
		e.call(http.MethodPost, "/servers/openvpn/certs", `{"name":"`+n+`"}`, http.StatusCreated)
	}
	d := decode[store.Device](t, e.call(http.MethodPost, "/devices", `{"name":"Phone"}`, http.StatusCreated))
	at := fmt.Sprintf("/devices/%d", d.ID)
	e.call(http.MethodPost, at+"/clients", `{"add":[{"server":"openvpn","name":"phone"}]}`, http.StatusNoContent)
	e.call(http.MethodPut, "/locations", fmt.Sprintf(`{"kind":"device","item":"%d","mode":"set","lat":1,"lon":2,"name":"Home"}`, d.ID), http.StatusNoContent)
	e.geo.files["2026-12"] = testPlaces
	e.call(http.MethodPut, "/geo", `{"enabled":true}`, http.StatusOK)
	if err := e.srv.updateGeo(ctx); err != nil {
		t.Fatal(err)
	}
	e.call(http.MethodPost, at+"/block", "", http.StatusOK)
	for _, n := range []string{"laptop", "lan"} {
		e.call(http.MethodPost, "/servers/openvpn/certs/"+n+"/revoke", "", http.StatusOK)
	}
	if p := e.page(); len(p.Clients)+len(p.Unplaced) != 0 {
		t.Fatalf("blocked and quiet: %s / %s", mapKeys(p.Clients), mapKeys(p.Unplaced))
	}
	list := []store.Attempt{
		{Time: e.now.Add(-2 * time.Hour), Kind: "revoked", Name: "phone", IP: "203.0.113.9"},
		{Time: e.now.Add(-time.Hour), Kind: "revoked", Name: "phone", IP: "198.51.100.9"},
		{Time: e.now.Add(-25 * time.Hour), Kind: "revoked", Name: "laptop", IP: "198.51.100.9"}, // long ago
		{Time: e.now.Add(-time.Hour), Kind: "revoked", Name: "ok", IP: "198.51.100.9"},          // its replaced certificate
		{Time: e.now.Add(-time.Hour), Kind: "revoked", Name: "lan", IP: "192.168.1.9"},
	}
	if err := e.db.AddAttempts(ctx, "openvpn", list, e.now); err != nil {
		t.Fatal(err)
	}
	p := e.page()
	if got := mapKeys(p.Clients); got != "phone@Kyiv, Ukraine(ip)" {
		t.Errorf("map: %s", got)
	} else if x := p.Clients[0].Tried; x == nil || x.Count != 2 || x.IP != "198.51.100.9" || !x.Last.Equal(e.now.Add(-time.Hour)) {
		t.Errorf("tried: %+v", x)
	}
	if got := mapKeys(p.Unplaced); got != "lan?local" {
		t.Errorf("not on the map: %s", got)
	}
	if c := e.ownersEnv.page().Devices[0].Clients[0]; c.Tried == nil || c.Tried.Count != 2 {
		t.Errorf("the device: %+v", c)
	}
	e.call(http.MethodPost, "/servers/openvpn/certs/phone/unrevoke", "", http.StatusOK)
	if c := e.ownersEnv.page().Devices[0].Clients[0]; c.Tried != nil {
		t.Errorf("unblocked: %+v", c)
	}
}
