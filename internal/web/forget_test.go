package web

import (
	"context"
	"net/http"
	"testing"

	"github.com/shuricksumy/trapdoor/internal/api"
	"github.com/shuricksumy/trapdoor/internal/store"
)

// A new client with a deleted one's name (or on a new server with a removed
// one's id) starts without anything that was set for the old one.
func TestForgetDeletedClient(t *testing.T) {
	e := newOwnersEnv(t)
	ctx := context.Background()
	add := func(name string) {
		t.Helper()
		if _, err := e.agent.Client.Server("wg0").AddPeer(ctx, api.NewPeer{Name: name}); err != nil {
			t.Fatal(err)
		}
		e.call(http.MethodPut, "/servers/wg0/emails/"+name, `{"email":"old@example.com"}`, http.StatusOK)
		e.call(http.MethodPut, "/servers/wg0/client-info/"+name, `{"note":"old","always_on":true}`, http.StatusOK)
		e.call(http.MethodPut, "/servers/wg0/limits/clients/"+name, `{"quota_mb":5}`, http.StatusOK)
		if err := e.db.SetClientNotify(ctx, "wg0", name, true); err != nil {
			t.Fatal(err)
		}
	}
	// left: how many clients still have an email address, note, messages, limits.
	left := func() [4]int {
		t.Helper()
		emails, err := e.db.ClientEmails(ctx, "wg0")
		if err != nil {
			t.Fatal(err)
		}
		infos, err := e.db.ClientInfos(ctx, "wg0")
		if err != nil {
			t.Fatal(err)
		}
		notify, err := e.db.ClientNotify(ctx, "wg0")
		if err != nil {
			t.Fatal(err)
		}
		all := map[string]*serverLimits{}
		if _, err := e.db.Setting(ctx, settingLimits, &all); err != nil {
			t.Fatal(err)
		}
		n := [4]int{len(emails), len(infos), len(notify["wg0"])}
		if sl := all["wg0"]; sl != nil {
			n[3] = len(sl.Clients)
		}
		return n
	}
	add("phone")
	add("laptop")
	if got := left(); got != [4]int{2, 2, 2, 2} {
		t.Fatalf("set: %v", got)
	}
	e.call(http.MethodDelete, "/servers/wg0/peers/phone", "", http.StatusNoContent)
	if got := left(); got != [4]int{1, 1, 1, 1} {
		t.Errorf("client deleted: %v, only laptop's should be left", got)
	}
	cabin := decode[store.Owner](t, e.call(http.MethodPost, "/owners", `{"kind":"place","name":"Cabin"}`, http.StatusCreated))
	if err := e.db.AssignClients(ctx, cabin.ID, []store.ClientKey{{Server: "wg0", Name: "laptop"}, {Server: "wg1", Name: "router"}}, nil, false); err != nil {
		t.Fatal(err)
	}
	e.call(http.MethodDelete, "/servers/wg0", "", http.StatusNoContent)
	if got := left(); got != [4]int{} {
		t.Errorf("server removed: %v left", got)
	}
	if of, err := e.db.Placements(ctx); err != nil || len(of) != 1 || of[store.ClientKey{Server: "wg1", Name: "router"}].Owner != cabin.ID {
		t.Errorf("another server's client: %v, %v", of, err)
	}
}
