package web

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/shuricksumy/trapdoor/internal/agent"
	"github.com/shuricksumy/trapdoor/internal/api"
	"github.com/shuricksumy/trapdoor/internal/auth"
	"github.com/shuricksumy/trapdoor/internal/config"
	"github.com/shuricksumy/trapdoor/internal/history"
	"github.com/shuricksumy/trapdoor/internal/pki"
	"github.com/shuricksumy/trapdoor/internal/store"
)

// ownersEnv: an OpenVPN server and two WireGuard servers, all real, except
// that live sessions are set by the test.
type ownersEnv struct {
	t     *testing.T
	h     http.Handler
	db    *store.DB
	box   *outbox
	agent *ownersAgent
}

type ownersAgent struct {
	*agent.Client
	down   string // this server does not answer
	online map[string][]api.Session
	kill   func(server, name string) error // nil: disconnects
	em     *api.Emergency
}

func (a *ownersAgent) Server(id string) AgentClient {
	return ownersServer{Client: a.Client.Server(id), id: id, a: a}
}

type ownersServer struct {
	*agent.Client
	id string
	a  *ownersAgent
}

func (s ownersServer) Sessions(context.Context) (api.Sessions, error) {
	return api.Sessions{Sessions: s.a.online[s.id]}, nil
}

func (s ownersServer) Peers(ctx context.Context) ([]api.Peer, error) {
	if s.a.down == s.id {
		return nil, &agent.APIError{Status: http.StatusBadGateway, Message: "no answer"}
	}
	return s.Client.Peers(ctx)
}

func (s ownersServer) UpdatePeer(ctx context.Context, name string, u api.PeerUpdate) (api.Peer, error) {
	if s.a.down == s.id {
		return api.Peer{}, &agent.APIError{Status: http.StatusBadGateway, Message: "no answer"}
	}
	return s.Client.UpdatePeer(ctx, name, u)
}

func (s ownersServer) KillName(_ context.Context, name string) (int, error) {
	if s.a.kill != nil {
		return 0, s.a.kill(s.id, name)
	}
	return 1, nil
}

func (s ownersServer) Emergency(context.Context) (api.EmergencyState, error) {
	return api.EmergencyState{Active: s.a.em}, nil
}

func (s ownersServer) EndEmergency(context.Context) error {
	s.a.em = nil
	return nil
}

func newOwnersEnv(t *testing.T) *ownersEnv {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "td.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	p, err := pki.Init(filepath.Join(t.TempDir(), "pki"), pki.InitOptions{}, pki.Options{})
	if err != nil {
		t.Fatal(err)
	}
	host := agent.NewHost("agent-secret", log, agent.New(config.Agent{Token: "agent-secret", OpenVPNDir: t.TempDir(), CCDDir: t.TempDir(), TOTPIssuer: "trapdoor", MgmtAddr: "127.0.0.1:1"}, log, p))
	host.EnableWireGuard(config.Agent{WireGuard: "file", WireGuardDir: t.TempDir()}, nil)
	ts := httptest.NewServer(host.Handler())
	t.Cleanup(ts.Close)
	a := &ownersAgent{Client: agent.NewClient(ts.URL, "agent-secret", 5*time.Second), online: map[string][]api.Session{}}
	for _, c := range []api.CreateServer{{ID: "wg0", Name: "Home"}, {ID: "wg1", Name: "Travel", Port: 51821, Subnet: "10.9.1.0/24"}} {
		c.Type, c.PublicHost = api.TypeWireGuard, "vpn.example.com"
		if _, err := a.CreateServer(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	e := &ownersEnv{t: t, db: db, box: &outbox{}, agent: a}
	e.h = New(Deps{Agent: a, Stats: &history.Stats{DB: db}, Auth: auth.New(db, auth.Options{}), APIToken: "tok",
		Location: time.UTC, Log: log, SendMail: e.box.send}).Handler()
	return e
}

func (e *ownersEnv) call(method, path, body string, want int) *httptest.ResponseRecorder {
	e.t.Helper()
	req := httptest.NewRequest(method, "/api/v1"+path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer tok")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	if rec.Code != want {
		e.t.Fatalf("%s %s %s: %d %s", method, path, body, rec.Code, rec.Body)
	}
	return rec
}

func (e *ownersEnv) page() OwnersPage {
	e.t.Helper()
	return decode[OwnersPage](e.t, e.call(http.MethodGet, "/owners", "", http.StatusOK))
}

func (e *ownersEnv) owner(name string) OwnerView {
	e.t.Helper()
	for _, o := range e.page().Owners {
		if o.Name == name {
			return o
		}
	}
	e.t.Fatalf("no %s", name)
	return OwnerView{}
}

// keys: "server/name:state" of each client, "*" when online.
func ownedKeys(list []OwnedClient) string {
	var out []string
	for _, c := range list {
		k := c.Server + "/" + c.Name + ":" + c.State
		if c.Online {
			k += "*"
		}
		out = append(out, k)
	}
	return strings.Join(out, " ")
}

func TestOwners(t *testing.T) {
	e := newOwnersEnv(t)
	e.call(http.MethodPost, "/servers/openvpn/certs", `{"name":"ann-laptop","validity_days":400}`, http.StatusCreated)
	e.call(http.MethodPost, "/servers/wg0/peers", `{"name":"ann-phone","notes":"Ann's phone"}`, http.StatusCreated)
	e.call(http.MethodPost, "/servers/wg1/peers", `{"name":"ann-phone"}`, http.StatusCreated)
	e.call(http.MethodPost, "/servers/wg0/peers", `{"name":"router"}`, http.StatusCreated)

	if p := e.page(); len(p.Servers) != 3 || len(p.Owners) != 0 || len(p.Free) != 4 {
		t.Fatalf("at first: %+v", p)
	}

	for _, bad := range []string{`{"kind":"robot","name":"x"}`, `{"kind":"person","name":" "}`, `{"kind":"person","name":"a\nb"}`,
		`{"kind":"person","name":"` + strings.Repeat("x", 65) + `"}`, `{"kind":"person","name":"x","email":"nope"}`} {
		e.call(http.MethodPost, "/owners", bad, http.StatusBadRequest)
	}
	ann := decode[store.Owner](t, e.call(http.MethodPost, "/owners", `{"kind":"person","name":" Ann ","email":"ann@example.com"}`, http.StatusCreated))
	cabin := decode[store.Owner](t, e.call(http.MethodPost, "/owners", `{"kind":"place","name":"Cabin"}`, http.StatusCreated))
	if ann.Name != "Ann" || ann.ID == cabin.ID {
		t.Fatalf("created: %+v %+v", ann, cabin)
	}
	e.call(http.MethodPost, "/owners", `{"kind":"place","name":"ann"}`, http.StatusConflict)
	annAt, cabinAt := "/owners/"+strconv.FormatInt(ann.ID, 10), "/owners/"+strconv.FormatInt(cabin.ID, 10)

	e.call(http.MethodPost, annAt+"/clients", `{}`, http.StatusBadRequest)
	e.call(http.MethodPost, annAt+"/clients", `{"add":[{"server":"nope","name":"x"}]}`, http.StatusBadRequest)
	e.call(http.MethodPost, annAt+"/clients", `{"add":[{"server":"wg0","name":"a/b"}]}`, http.StatusBadRequest)
	e.call(http.MethodPost, "/owners/999/clients", `{"add":[{"server":"wg0","name":"router"}]}`, http.StatusNotFound)
	e.call(http.MethodPost, annAt+"/clients", `{"add":[{"server":"openvpn","name":"ann-laptop"},{"server":"wg0","name":"ann-phone"},{"server":"wg0","name":"router"}]}`, http.StatusNoContent)
	// A client belongs to one owner: giving it to the cabin takes it from Ann.
	e.call(http.MethodPost, cabinAt+"/clients", `{"add":[{"server":"wg0","name":"router"}],"always_on":true}`, http.StatusNoContent)

	e.agent.online["wg0"] = []api.Session{{Name: "ann-phone", ConnectedSince: time.Now().Add(-time.Hour)}}
	if got := ownedKeys(e.owner("Ann").Clients); got != "wg0/ann-phone:ok* openvpn/ann-laptop:ok" {
		t.Errorf("Ann: %s", got)
	}
	if c := e.owner("Cabin").Clients; ownedKeys(c) != "wg0/router:ok" || !c[0].AlwaysOn {
		t.Errorf("Cabin: %+v", c)
	}
	if got := ownedKeys(e.page().Free); got != "wg1/ann-phone:ok" {
		t.Errorf("free: %s", got)
	}
	refs := decode[map[string]OwnerRef](t, e.call(http.MethodGet, "/servers/wg0/owners", "", http.StatusOK))
	if len(refs) != 2 || refs["router"].Name != "Cabin" || refs["ann-phone"].Kind != "person" {
		t.Errorf("wg0's owners: %+v", refs)
	}

	// A server that does not answer: its clients stay with their owner.
	e.agent.down = "wg0"
	if p := e.page(); ownedKeys(e.owner("Cabin").Clients) != "wg0/router:unknown" || p.Servers[1].Error == "" {
		t.Errorf("wg0 down: %+v", p)
	}
	e.agent.down = ""

	// Disabled and revoked clients stay too; a deleted one is forgotten.
	e.call(http.MethodPut, "/servers/wg0/peers/router", `{"disabled":true}`, http.StatusOK)
	e.call(http.MethodPost, "/servers/openvpn/certs/ann-laptop/revoke", ``, http.StatusOK)
	if a, c := ownedKeys(e.owner("Ann").Clients), ownedKeys(e.owner("Cabin").Clients); !strings.Contains(a, "ann-laptop:off") || c != "wg0/router:off" {
		t.Errorf("off: %s, %s", a, c)
	}
	e.call(http.MethodDelete, "/servers/wg0/peers/ann-phone", "", http.StatusNoContent)
	e.call(http.MethodPost, "/servers/wg0/peers", `{"name":"ann-phone"}`, http.StatusCreated)
	if got := ownedKeys(e.owner("Ann").Clients); got != "openvpn/ann-laptop:off" {
		t.Errorf("a new client with an old name belongs to nobody: %s", got)
	}
	// Deleted behind trapdoor's back.
	if err := e.db.AssignClients(context.Background(), ann.ID, []store.ClientKey{{Server: "wg0", Name: "gone"}}, nil, false); err != nil {
		t.Fatal(err)
	}
	if got := ownedKeys(e.owner("Ann").Clients); !strings.Contains(got, "wg0/gone:missing") {
		t.Errorf("gone: %s", got)
	}
	// Removing one that belongs to someone else changes nothing.
	e.call(http.MethodPost, annAt+"/clients", `{"remove":[{"server":"wg0","name":"gone"},{"server":"wg0","name":"router"}]}`, http.StatusNoContent)
	if got := ownedKeys(e.owner("Cabin").Clients); got != "wg0/router:off" {
		t.Errorf("Cabin after Ann's removal: %s", got)
	}

	// Changes keep what is left out; deleting keeps the clients.
	o := decode[store.Owner](t, e.call(http.MethodPut, annAt, `{"note":" Moves a lot "}`, http.StatusOK))
	if o.Note != "Moves a lot" || o.Email != "ann@example.com" || o.Name != "Ann" {
		t.Errorf("updated: %+v", o)
	}
	e.call(http.MethodPut, annAt, `{"name":"CABIN"}`, http.StatusConflict)
	e.call(http.MethodPut, annAt, `{"note":"`+strings.Repeat("x", maxNote+1)+`"}`, http.StatusBadRequest)
	e.call(http.MethodDelete, cabinAt, "", http.StatusNoContent)
	e.call(http.MethodDelete, cabinAt, "", http.StatusNotFound)
	if got := ownedKeys(e.page().Free); !strings.Contains(got, "wg0/router:off") {
		t.Errorf("the router is still there: %s", got)
	}

	// Removing a server forgets who its clients belonged to.
	e.call(http.MethodPost, annAt+"/clients", `{"add":[{"server":"wg1","name":"ann-phone"}]}`, http.StatusNoContent)
	e.call(http.MethodPut, "/servers/wg1/purpose", `{"purpose":"x"}`, http.StatusOK)
	e.call(http.MethodDelete, "/servers/wg1", "", http.StatusNoContent)
	if got := ownedKeys(e.owner("Ann").Clients); got != "openvpn/ann-laptop:off" {
		t.Errorf("after wg1 went: %s", got)
	}
	if m, err := e.db.Purposes(context.Background()); err != nil || len(m) != 0 {
		t.Errorf("purposes: %v %v", m, err)
	}
}

func TestPurpose(t *testing.T) {
	e := newOwnersEnv(t)
	e.call(http.MethodPut, "/servers/wg0/purpose", `{"purpose":" Reach home "}`, http.StatusOK)
	e.call(http.MethodPut, "/servers/nope/purpose", `{"purpose":"x"}`, http.StatusNotFound)
	e.call(http.MethodPut, "/servers/wg0/purpose", `{"purpose":"a\nb"}`, http.StatusBadRequest)
	e.call(http.MethodPut, "/servers/wg0/purpose", `{"purpose":"`+strings.Repeat("x", maxPurpose+1)+`"}`, http.StatusBadRequest)
	purpose := func() string {
		for _, s := range decode[[]api.ServerSummary](t, e.call(http.MethodGet, "/servers", "", http.StatusOK)) {
			if s.ID == "wg0" {
				return s.Purpose
			}
		}
		return "no wg0"
	}
	if p := purpose(); p != "Reach home" {
		t.Errorf("purpose: %q", p)
	}
	e.call(http.MethodPut, "/servers/wg0/purpose", `{"purpose":""}`, http.StatusOK)
	if p := purpose(); p != "" {
		t.Errorf("removed: %q", p)
	}
}

func TestSendOwner(t *testing.T) {
	e := newOwnersEnv(t)
	e.call(http.MethodPost, "/servers/wg0/peers", `{"name":"phone"}`, http.StatusCreated)
	e.call(http.MethodPost, "/servers/wg1/peers", `{"name":"phone","notes":"Ann abroad"}`, http.StatusCreated)
	e.call(http.MethodPost, "/servers/wg1/peers", `{"name":"other"}`, http.StatusCreated)
	e.call(http.MethodPost, "/servers/wg1/peers", `{"name":"off"}`, http.StatusCreated)
	e.call(http.MethodPut, "/servers/wg1/peers/off", `{"disabled":true}`, http.StatusOK)
	e.call(http.MethodPut, "/servers/wg0/purpose", `{"purpose":"Reach home"}`, http.StatusOK)
	id := decode[store.Owner](t, e.call(http.MethodPost, "/owners", `{"kind":"person","name":"Ann"}`, http.StatusCreated)).ID
	at := "/owners/" + strconv.FormatInt(id, 10)
	e.call(http.MethodPost, at+"/clients", `{"add":[{"server":"wg0","name":"phone"},{"server":"wg1","name":"phone"},{"server":"wg1","name":"off"}]}`, http.StatusNoContent)

	both := `"clients":[{"server":"wg0","name":"phone"},{"server":"wg1","name":"phone"}]`
	e.call(http.MethodPost, at+"/send", `{"email":"ann@example.com",`+both+`}`, http.StatusBadRequest) // email is not set up
	e.call(http.MethodPut, "/email", `{"enabled":true,"host":"smtp.example.com","port":587,"security":"starttls","from":"vpn@example.com"}`, http.StatusOK)
	for _, bad := range []string{
		`{` + both + `}`,                // no address known
		`{"email":"nope",` + both + `}`, // not an address
		`{"email":"ann@example.com"}`,   // nothing chosen
		`{"email":"ann@example.com","clients":[{"server":"wg1","name":"other"}]}`, // not hers
		`{"email":"ann@example.com","clients":[{"server":"wg1","name":"off"}]}`,   // disabled
	} {
		e.call(http.MethodPost, at+"/send", bad, http.StatusBadRequest)
	}
	if n := len(e.box.take()); n != 0 {
		t.Fatalf("%d emails sent by refused requests", n)
	}

	e.call(http.MethodPost, at+"/send", `{"email":"ann@example.com","note":"Call me.",`+both+`}`, http.StatusOK)
	sent := e.box.take()
	if len(sent) != 1 || sent[0].To[0] != "ann@example.com" || len(sent[0].Attachments) != 2 {
		t.Fatalf("sent: %+v", sent)
	}
	m := sent[0]
	if m.Attachments[0].Name != "phone.conf" || m.Attachments[1].Name != "phone-2.conf" || string(m.Attachments[0].Data) == string(m.Attachments[1].Data) {
		t.Errorf("files: %s, %s", m.Attachments[0].Name, m.Attachments[1].Name)
	}
	for _, want := range []string{"phone.conf: phone, Home (WireGuard)\n  For: Reach home\n", "phone-2.conf: Ann abroad, Travel (WireGuard)\n", "Import each attached .conf file", "Call me."} {
		if !strings.Contains(m.Text, want) {
			t.Errorf("no %q in:\n%s", want, m.Text)
		}
	}
	if n := strings.Count(m.Text, "Install WireGuard"); n != 1 {
		t.Errorf("the app's steps %d times:\n%s", n, m.Text)
	}
	if o := e.owner("Ann"); o.Email != "ann@example.com" {
		t.Errorf("address not kept: %+v", o.Owner)
	}
	e.call(http.MethodPost, at+"/send", `{"clients":[{"server":"wg0","name":"phone"}]}`, http.StatusOK)
	if sent := e.box.take(); len(sent) != 1 || !strings.Contains(sent[0].Text, "Open the attached") && !strings.Contains(sent[0].Text, "attached phone.conf") {
		t.Errorf("one: %+v", sent)
	}
}
