package web

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/shuricksumy/trapdoor/internal/api"
	"github.com/shuricksumy/trapdoor/internal/auth"
	"github.com/shuricksumy/trapdoor/internal/history"
	"github.com/shuricksumy/trapdoor/internal/store"
)

func (e *ownersEnv) device(name string) DeviceView {
	e.t.Helper()
	for _, d := range e.page().Devices {
		if d.Name == name {
			return d
		}
	}
	e.t.Fatalf("no device %s", name)
	return DeviceView{}
}

func TestDevices(t *testing.T) {
	e := newOwnersEnv(t)
	for _, c := range [][2]string{{"wg0", "phone"}, {"wg1", "phone"}, {"wg0", "laptop"}} {
		e.call(http.MethodPost, "/servers/"+c[0]+"/peers", `{"name":"`+c[1]+`"}`, http.StatusCreated)
	}
	ann := decode[store.Owner](t, e.call(http.MethodPost, "/owners", `{"kind":"person","name":"Ann"}`, http.StatusCreated))
	annID := strconv.FormatInt(ann.ID, 10)
	for _, bad := range []string{`{"name":""}`, `{"name":"a\nb"}`, `{"name":"x","owner_id":99}`, `{"name":"x","comment":"` + strings.Repeat("x", maxNote+1) + `"}`} {
		e.call(http.MethodPost, "/devices", bad, http.StatusBadRequest)
	}
	d := decode[store.Device](t, e.call(http.MethodPost, "/devices", `{"name":" iPhone ","comment":"Blue case"}`, http.StatusCreated))
	at := "/devices/" + strconv.FormatInt(d.ID, 10)
	if d.Name != "iPhone" || d.OwnerID != 0 {
		t.Fatalf("created: %+v", d)
	}

	// On a device of nobody: not free any more, but no one's.
	e.call(http.MethodPost, "/owners/"+annID+"/clients", `{"add":[{"server":"wg0","name":"phone"},{"server":"wg0","name":"laptop"}]}`, http.StatusNoContent)
	e.call(http.MethodPost, at+"/clients", `{"add":[{"server":"wg0","name":"phone"},{"server":"wg1","name":"phone"}],"always_on":true}`, http.StatusNoContent)
	if got := ownedKeys(e.device("iPhone").Clients); got != "wg0/phone:ok wg1/phone:ok" {
		t.Errorf("iPhone: %s", got)
	}
	if a, free := ownedKeys(e.owner("Ann").Clients), ownedKeys(e.page().Free); a != "wg0/laptop:ok" || free != "" {
		t.Errorf("the device took the phone from Ann: %q, free %q", a, free)
	}
	refs := decode[map[string]OwnerRef](t, e.call(http.MethodGet, "/servers/wg0/owners", "", http.StatusOK))
	if r := refs["phone"]; r.ID != 0 || r.Device == nil || r.Device.Name != "iPhone" {
		t.Errorf("ref: %+v", refs)
	}

	// The device goes to Ann with everything on it.
	e.call(http.MethodPut, at, `{"owner_id":`+annID+`}`, http.StatusOK)
	a := e.owner("Ann").Clients
	if ownedKeys(a) != "wg0/laptop:ok wg0/phone:ok wg1/phone:ok" || a[0].Device != 0 || a[1].Device != d.ID || !a[1].AlwaysOn {
		t.Errorf("Ann: %+v", a)
	}
	if got := e.device("iPhone"); got.Comment != "Blue case" || got.OwnerID != ann.ID {
		t.Errorf("kept: %+v", got)
	}

	// Given to Ann directly, it leaves the device; removed from it, it is free.
	e.call(http.MethodPost, "/owners/"+annID+"/clients", `{"add":[{"server":"wg1","name":"phone"}]}`, http.StatusNoContent)
	if got := ownedKeys(e.device("iPhone").Clients); got != "wg0/phone:ok" {
		t.Errorf("after wg1/phone left: %s", got)
	}
	e.call(http.MethodPost, at+"/clients", `{"remove":[{"server":"wg0","name":"phone"}]}`, http.StatusNoContent)
	if got := ownedKeys(e.page().Free); got != "wg0/phone:ok" {
		t.Errorf("free: %s", got)
	}
	e.call(http.MethodPost, at+"/clients", `{"add":[{"server":"wg0","name":"phone"}]}`, http.StatusNoContent)

	// Without the person the device is nobody's; without the device its
	// connections stay with the person.
	cabin := decode[store.Owner](t, e.call(http.MethodPost, "/owners", `{"kind":"place","name":"Cabin","email":"cabin@example.com"}`, http.StatusCreated))
	e.call(http.MethodDelete, "/owners/"+annID, "", http.StatusNoContent)
	if got := e.device("iPhone"); got.OwnerID != 0 || ownedKeys(got.Clients) != "wg0/phone:ok" {
		t.Errorf("without Ann: %+v", got)
	}
	e.call(http.MethodPut, at, `{"owner_id":`+strconv.FormatInt(cabin.ID, 10)+`}`, http.StatusOK)
	e.call(http.MethodDelete, at, "", http.StatusNoContent)
	e.call(http.MethodDelete, at, "", http.StatusNotFound)
	if got := ownedKeys(e.owner("Cabin").Clients); got != "wg0/phone:ok" {
		t.Errorf("without the device: %s", got)
	}

	// A deleted client leaves its device; one of a removed server too.
	d2 := decode[store.Device](t, e.call(http.MethodPost, "/devices", `{"name":"Laptop"}`, http.StatusCreated))
	at = "/devices/" + strconv.FormatInt(d2.ID, 10)
	e.call(http.MethodPost, at+"/clients", `{"add":[{"server":"wg0","name":"laptop"},{"server":"wg1","name":"phone"}]}`, http.StatusNoContent)
	e.call(http.MethodDelete, "/servers/wg0/peers/laptop", "", http.StatusNoContent)
	e.call(http.MethodDelete, "/servers/wg1", "", http.StatusNoContent)
	if got := ownedKeys(e.device("Laptop").Clients); got != "" {
		t.Errorf("left on the laptop: %s", got)
	}
}

// An unanswered server keeps its clients on their device, not among the free ones.
func TestDeviceServerDown(t *testing.T) {
	e := newOwnersEnv(t)
	e.call(http.MethodPost, "/servers/wg0/peers", `{"name":"phone"}`, http.StatusCreated)
	d := decode[store.Device](t, e.call(http.MethodPost, "/devices", `{"name":"iPhone"}`, http.StatusCreated))
	e.call(http.MethodPost, "/devices/"+strconv.FormatInt(d.ID, 10)+"/clients", `{"add":[{"server":"wg0","name":"phone"}]}`, http.StatusNoContent)
	e.agent.down = "wg0"
	if p := e.page(); ownedKeys(p.Devices[0].Clients) != "wg0/phone:unknown" || len(p.Free) != 0 {
		t.Errorf("%+v", p)
	}
}

type nodesAgent struct{ *ownersAgent }

func (a nodesAgent) Info(ctx context.Context) (api.AgentInfo, error) {
	info, err := a.ownersAgent.Info(ctx)
	info.Hosts = []api.HostStatus{{Name: "vps", Machine: "frankfurt", Error: "no answer"}}
	return info, err
}

func TestNodeDescriptions(t *testing.T) {
	e := newOwnersEnv(t)
	e.h = New(Deps{Agent: nodesAgent{e.agent}, Stats: &history.Stats{DB: e.db}, Auth: auth.New(e.db, auth.Options{}), Log: slog.New(slog.NewTextHandler(io.Discard, nil)), APIToken: "tok"}).Handler()
	e.call(http.MethodPut, "/node-descriptions", `{"node":"","description":" Home "}`, http.StatusOK)
	e.call(http.MethodPut, "/node-descriptions", `{"node":"vps","description":"Internet abroad"}`, http.StatusOK)
	e.call(http.MethodPut, "/node-descriptions", `{"node":"nope","description":"x"}`, http.StatusNotFound)
	e.call(http.MethodPut, "/node-descriptions", `{"node":"","description":"a\nb"}`, http.StatusBadRequest)
	n := e.page().Nodes
	if len(n) != 2 || n[0].Host != "" || n[0].Name != "main" || n[0].Description != "Home" || n[1].Description != "Internet abroad" || n[1].Error == "" {
		t.Errorf("nodes: %+v", n)
	}
	e.call(http.MethodPut, "/node-descriptions", `{"node":"vps","description":""}`, http.StatusOK)
	if m := decode[map[string]string](t, e.call(http.MethodGet, "/node-descriptions", "", http.StatusOK)); len(m) != 1 || m[""] != "Home" {
		t.Errorf("descriptions: %v", m)
	}
}
