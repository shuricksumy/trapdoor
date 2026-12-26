package agent

import (
	"cmp"
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"math/big"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/shuricksumy/trapdoor/internal/api"
	"github.com/shuricksumy/trapdoor/internal/ccd"
	"github.com/shuricksumy/trapdoor/internal/ccdnet"
	"github.com/shuricksumy/trapdoor/internal/connlog"
	"github.com/shuricksumy/trapdoor/internal/httpx"
	"github.com/shuricksumy/trapdoor/internal/mgmt"
	"github.com/shuricksumy/trapdoor/internal/pki"
	"github.com/shuricksumy/trapdoor/internal/serverconf"
)

// Emergency access: a device that was off for years comes back with a
// profile the server refuses by now (login, expired certificate, ciphers).
// An admin lets this one client in for a limited time, reaches it at its VPN
// address and installs a new profile.
//
// The server itself is not touched. A second OpenVPN with the same CA, keys
// and port, but lenient about everything except who the client is, runs next
// to it:
//
//   - it accepts one certificate name only (verify-x509-name);
//   - connections reach it only from the internet addresses the device was
//     seen at: a NAT rule sends those from the server's port to it;
//   - the device can answer, but not open connections itself;
//   - for an expired certificate its clock is set back (libfaketime).
//
// The agent decides everything and writes it to <dir>/trapdoor-emergency/;
// the VPN container (docker/vpn-entrypoint.sh, emergency_sync) runs it, and
// ends it at the time in env even when the agent is gone.

const (
	emDir = "trapdoor-emergency"
	// emSources: how many of the device's addresses are let in (the latest).
	emSources = 4
	// emSessionID is added to the client ids of emergency sessions, so that
	// they differ from the server's own.
	emSessionID = int64(1) << 40
	emEvery     = 5 * time.Second
	// emQuiet: while the device is connected there is little to follow, and
	// every look leaves lines in OpenVPN's log.
	emQuiet = 30 * time.Second
)

// emState is what the agent remembers (state.json).
type emState struct {
	Client       string       `json:"client"`
	Since        time.Time    `json:"since"`
	Until        time.Time    `json:"until"`
	AllowRevoked bool         `json:"allow_revoked"`
	Address      netip.Addr   `json:"address"`
	Fixed        bool         `json:"fixed"`
	Port         int          `json:"port"`
	Mgmt         int          `json:"mgmt"`
	Sources      []netip.Addr `json:"sources"` // the latest last
	// Shared: other clients come from the same address (devices in one home
	// network). Then only every other connection is sent here: a device
	// that lands on the wrong side tries again.
	Shared bool `json:"shared"`
	// Clock is the date certificates are checked against; zero = today.
	Clock time.Time `json:"clock,omitzero"`
	// Stale are the last refused attempts, "ip port time": the kernel must
	// forget them, or a device that keeps its port stays on the same side.
	Stale []string `json:"stale,omitempty"`
}

type emergency struct {
	s   *Server
	dir string

	mu     sync.Mutex
	loaded bool
	st     *emState // nil = off
	seen   map[string]time.Time
	online time.Time  // the device was seen connected
	looked time.Time  // the last follow
	fake   Management // tests
}

func (s *Server) emergency() *emergency {
	s.emOnce.Do(func() { s.em = &emergency{s: s, dir: filepath.Join(s.cfg.OpenVPNDir, emDir)} })
	return s.em
}

func (s *Server) registerEmergencyRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /emergency", func(w http.ResponseWriter, r *http.Request) {
		httpx.WriteJSON(w, http.StatusOK, s.emergency().state(r.Context()))
	})
	mux.HandleFunc("POST /emergency", s.withPKI(s.handleStartEmergency))
	mux.HandleFunc("DELETE /emergency", func(w http.ResponseWriter, _ *http.Request) {
		if err := s.emergency().end("ended"); err != nil {
			httpx.WriteError(w, http.StatusInternalServerError, err.Error())
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}

func (e *emergency) path(name string) string { return filepath.Join(e.dir, name) }

// load reads state.json once; after that memory and file are the same.
func (e *emergency) load() *emState {
	if !e.loaded {
		e.loaded = true
		data, err := os.ReadFile(e.path("state.json"))
		if err == nil {
			var st emState
			if err := json.Unmarshal(data, &st); err == nil && pki.ValidName(st.Client) {
				e.st = &st
			}
		}
	}
	return e.st
}

// unavailable says why this installation cannot do it ("" = it can).
func (e *emergency) unavailable() string {
	if e.s.firewallMode() != FirewallFile {
		return "Emergency access needs trapdoor's Docker setup, where the VPN container runs it."
	}
	host, _, _ := net.SplitHostPort(e.s.cfg.MgmtAddr)
	if ip, err := netip.ParseAddr(host); host != "localhost" && (err != nil || !ip.IsLoopback()) {
		return "Emergency access needs the agent to share the VPN container's network (network_mode: service:vpn)."
	}
	return ""
}

func (e *emergency) mgmt(st *emState) Management {
	if e.fake != nil {
		return e.fake
	}
	return &mgmt.Client{Addr: fmt.Sprintf("127.0.0.1:%d", st.Mgmt), Timeout: 2 * time.Second}
}

func (e *emergency) state(ctx context.Context) api.EmergencyState {
	out := api.EmergencyState{Reason: e.unavailable(), Active: e.active(ctx)}
	out.Available = out.Reason == ""
	return out
}

// current is the state while emergency access is on, a copy.
func (e *emergency) current() *emState {
	e.mu.Lock()
	defer e.mu.Unlock()
	st := e.load()
	if st == nil || !time.Now().Before(st.Until) {
		return nil
	}
	c := *st
	c.Sources, c.Stale = slices.Clone(st.Sources), slices.Clone(st.Stale)
	return &c
}

// active describes the emergency access that is on, or returns nil.
func (e *emergency) active(ctx context.Context) *api.Emergency {
	st := e.current()
	if st == nil {
		return nil
	}
	out := &api.Emergency{Client: st.Client, Since: st.Since, Until: st.Until, State: api.EmergencyWaiting,
		Address: st.Address.String(), Fixed: st.Fixed, AllowRevoked: st.AllowRevoked, Clock: st.Clock, From: []string{}}
	if text, err := e.s.ccd.Read(st.Client); err == nil {
		out.Label = ccd.Note(text)
	}
	for _, a := range slices.Backward(st.Sources) {
		out.From = append(out.From, a.String())
	}
	if e.s.stopped() {
		out.State, out.Error = api.EmergencyError, "the server is stopped"
		return out
	}
	switch state, msg := e.status(st); state {
	case "ok":
	case "error":
		out.State, out.Error = api.EmergencyError, msg
		return out
	default:
		out.State = api.EmergencyStarting
		return out
	}
	if ss, err := e.sessions(ctx, st); err == nil && len(ss) > 0 {
		out.State, out.RealAddress, out.ConnectedSince = api.EmergencyConnected, ss[0].RealAddress, ss[0].ConnectedSince
	} else if ev := e.log(ctx, st); len(ev) > 0 {
		for _, x := range slices.Backward(ev) {
			if x.Name == st.Client && refusedKind(x.Kind) {
				out.Refused = x.Kind
				break
			}
		}
	}
	return out
}

func refusedKind(k string) bool {
	switch k {
	case api.ConnLogin, api.ConnRevoked, api.ConnExpired, api.ConnCert, api.ConnCipher, api.ConnRejected, api.ConnTimeout, api.ConnTLS:
		return true
	}
	return false
}

// status is the VPN container's answer to the files written last.
func (e *emergency) status(st *emState) (state, msg string) {
	data, err := os.ReadFile(e.path("status"))
	if err != nil {
		return "", ""
	}
	f := strings.SplitN(strings.TrimSpace(string(data)), " ", 3)
	if len(f) < 2 || f[1] != hashOf(e.env(st)) {
		return "", ""
	}
	if len(f) == 3 {
		msg = f[2]
	}
	return f[0], msg
}

// sessions of the device. Their times come from a clock that may be set
// back, so they are moved to today's; once per session, since the start
// identifies it in the history.
func (e *emergency) sessions(ctx context.Context, st *emState) ([]api.Session, error) {
	ms, err := e.mgmt(st).Status(ctx)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC().Truncate(time.Second)
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.seen == nil {
		e.seen = map[string]time.Time{}
	}
	var out []api.Session
	for _, x := range ms.Sessions {
		if x.Name != st.Client || x.VirtualAddress == "" {
			continue // still connecting
		}
		k := fmt.Sprintf("%d %s %d", x.ClientID, x.RealAddress, x.ConnectedSince.Unix())
		since, ok := e.seen[k]
		if !ok {
			since = now
			if ago := ms.Time.Sub(x.ConnectedSince); ago > 0 && ago < now.Sub(st.Since) {
				since = now.Add(-ago)
			}
			e.seen[k] = since
		}
		from := x.RealAddress
		if ap, ok := addrPort(from); ok {
			from = ap.String()
		}
		out = append(out, api.Session{ClientID: emSessionID + x.ClientID, Name: x.Name, RealAddress: from,
			VirtualAddress: x.VirtualAddress, BytesReceived: x.BytesReceived, BytesSent: x.BytesSent,
			ConnectedSince: since, Cipher: x.Cipher, Emergency: true})
	}
	if len(out) > 0 {
		e.online = time.Now()
	}
	return out, nil
}

func (e *emergency) log(ctx context.Context, st *emState) []api.ConnEvent {
	lines, err := e.mgmt(st).Log(ctx)
	if err != nil {
		return nil
	}
	return connlog.Parse(lines)
}

// activeSessions are the emergency sessions to list with the server's own.
func (e *emergency) activeSessions(ctx context.Context) []api.Session {
	st := e.current()
	if st == nil {
		return nil
	}
	ss, err := e.sessions(ctx, st)
	if err != nil {
		return nil
	}
	return ss
}

type emError struct {
	status int
	msg    string
}

func (e emError) Error() string { return e.msg }

func (s *Server) handleStartEmergency(w http.ResponseWriter, r *http.Request) {
	var req api.EmergencyRequest
	if !decodeBody(w, r, &req) {
		return
	}
	if err := s.emergency().start(r.Context(), req); err != nil {
		var ee emError
		if errors.As(err, &ee) {
			httpx.WriteError(w, ee.status, ee.msg)
			return
		}
		s.log.Error("emergency access", "err", err)
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	httpx.WriteJSON(w, http.StatusOK, s.emergency().state(r.Context()))
}

func (e *emergency) start(ctx context.Context, req api.EmergencyRequest) error {
	bad := func(status int, format string, a ...any) error { return emError{status, fmt.Sprintf(format, a...)} }
	if why := e.unavailable(); why != "" {
		return bad(http.StatusConflict, "%s", why)
	}
	if req.Minutes < 5 || req.Minutes > api.EmergencyMaxMinutes {
		return bad(http.StatusBadRequest, "minutes: 5 to %d", api.EmergencyMaxMinutes)
	}
	var src netip.Addr
	if req.Address != "" {
		a, err := netip.ParseAddr(req.Address)
		if err != nil || !a.Unmap().Is4() || a.IsUnspecified() {
			return bad(http.StatusBadRequest, "address: an IPv4 address, like 203.0.113.7")
		}
		src = a.Unmap()
	}
	if e.s.stopped() {
		return bad(http.StatusConflict, "%s", errStopped)
	}
	certs, err := e.clientCerts(ctx, req.Client)
	if err != nil {
		return err
	}
	if len(certs) == 0 || !pki.ValidName(req.Client) {
		return bad(http.StatusNotFound, "no client %s", req.Client)
	}
	// From here on the PKI's own name: it becomes a file name and a config line.
	client := certs[len(certs)-1].Name
	if c := certs[len(certs)-1]; c.Status == pki.StatusRevoked && !req.AllowRevoked {
		return bad(http.StatusConflict, "%s is revoked; letting it in needs a separate confirmation (allow_revoked)", req.Client)
	}
	if ms, err := e.s.mgmt.Status(ctx); err == nil {
		for _, x := range ms.Sessions {
			if x.Name == req.Client {
				return bad(http.StatusConflict, "%s is connected already, at %s", req.Client, x.VirtualAddress)
			}
		}
	}

	e.mu.Lock()
	st := e.load()
	now := time.Now().UTC().Truncate(time.Second)
	if st != nil && !now.Before(st.Until) {
		st = nil
	}
	if st != nil && st.Client != req.Client {
		e.mu.Unlock()
		return bad(http.StatusConflict, "emergency access is on for %s; end it first", st.Client)
	}
	next := emState{Client: client, Since: now}
	if st != nil {
		next = *st
	} else {
		e.seen, e.online = nil, time.Time{}
		if next.Address, next.Fixed, err = e.pickAddress(ctx, req.Client); err == nil {
			next.Port, next.Mgmt, err = freePorts()
		}
		if err != nil {
			e.mu.Unlock()
			return err
		}
	}
	next.Until, next.AllowRevoked = now.Add(time.Duration(req.Minutes)*time.Minute), req.AllowRevoked
	if src.IsValid() {
		next.Sources = addSource(next.Sources, src)
	}
	e.follow(ctx, &next, certs)
	err = e.write(&next, certs)
	if err == nil {
		e.st = &next
	}
	e.mu.Unlock()
	if err != nil {
		_ = e.end("could not start")
		return err
	}
	e.s.log.Warn("emergency access on", "client", next.Client, "until", next.Until, "address", next.Address, "revoked", next.AllowRevoked)

	deadline := time.Now().Add(e.s.firewallWait())
	for {
		state, msg := e.status(&next)
		switch {
		case state == "ok":
			return nil
		case state == "error":
			_ = e.end("could not start")
			return bad(http.StatusBadGateway, "%s could not start emergency access: %s", fwContainer, msg)
		case ctx.Err() != nil || time.Now().After(deadline):
			_ = e.end("could not start")
			return bad(http.StatusBadGateway, "%s did not start emergency access. Is it running, and as new as the agent? Update all containers together (docker compose pull && docker compose up -d)", fwContainer)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// end switches it off; the VPN container stops when env is gone.
func (e *emergency) end(why string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	st := e.load()
	if st == nil {
		return nil
	}
	// env first: without it nothing runs, whatever happens to the rest.
	if err := os.Remove(e.path("env")); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := removeBusyDir(e.dir); err != nil {
		return err
	}
	e.st = nil
	e.s.log.Warn("emergency access off", "client", st.Client, "why", why)
	return nil
}

// removeBusyDir removes a folder the VPN container may be writing its answer
// into: a file that appears while the folder is emptied fails the removal, so
// it is tried again for up to 2 seconds.
func removeBusyDir(dir string) error {
	var err error
	for range 40 {
		if err = os.RemoveAll(dir); err == nil {
			return nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	return err
}

// endFor ends it when it is on for this client (revoked or removed now).
func (e *emergency) endFor(client, why string) {
	if st := e.current(); st != nil && st.Client == client {
		if err := e.end(why); err != nil {
			e.s.log.Error("emergency access not ended", "client", client, "err", err)
		}
	}
}

// tick ends it in time and follows the device: its address, and whether its
// certificate needs an older date.
func (e *emergency) tick(ctx context.Context) {
	e.mu.Lock()
	st := e.load()
	if st == nil {
		e.mu.Unlock()
		return
	}
	if !time.Now().Before(st.Until) {
		e.mu.Unlock()
		if err := e.end("time is up"); err != nil {
			e.s.log.Error("emergency access not ended", "err", err)
		}
		return
	}
	defer e.mu.Unlock()
	if e.s.stopped() || e.s.PKI() == nil {
		return
	}
	certs, err := e.clientCerts(ctx, st.Client)
	if err != nil || len(certs) == 0 {
		return
	}
	if time.Since(e.online) < 2*emQuiet && time.Since(e.looked) < emQuiet {
		return
	}
	next := *st
	next.Sources, next.Stale = slices.Clone(st.Sources), slices.Clone(st.Stale)
	e.follow(ctx, &next, certs)
	if err := e.write(&next, certs); err != nil {
		e.s.log.Warn("emergency access not updated", "err", err)
		return
	}
	e.st = &next
}

// follow learns from both logs and the sessions; problems reading them
// leave st as it is.
func (e *emergency) follow(ctx context.Context, st *emState, certs []pki.Cert) {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	e.looked = time.Now()
	var stale []string
	old := "" // the serial number of the certificate the device has
	if lines, err := e.s.mgmt.Log(ctx); err == nil {
		for _, x := range connlog.Parse(lines) {
			ap, ok := addrPort(x.Address)
			if !ok {
				continue
			}
			if x.Name == st.Client && refusedKind(x.Kind) {
				st.Sources = addSource(st.Sources, ap.Addr())
				stale = append(stale, fmt.Sprintf("%s %d %d", ap.Addr(), ap.Port(), x.Time.Unix()))
				// A renewed one that has expired since is refused as revoked.
				old = cmp.Or(x.Serial, old)
			}
		}
	}
	if st.Shared || len(st.Sources) == 0 {
		// nothing to find out
	} else if ms, err := e.s.mgmt.Status(ctx); err == nil {
		for _, x := range ms.Sessions {
			if ap, ok := addrPort(x.RealAddress); ok && x.Name != st.Client && slices.Contains(st.Sources, ap.Addr()) {
				st.Shared = true
			}
		}
	}
	if st.Port > 0 {
		for _, x := range e.log(ctx, st) {
			switch {
			case x.Kind == api.ConnRejected && x.Detail == api.RejectX509Name: // someone else's device
				st.Shared = true
				if ap, ok := addrPort(x.Address); ok {
					stale = append(stale, fmt.Sprintf("%s %d %d", ap.Addr(), ap.Port(), x.Time.Unix()))
				}
			case x.Kind == api.ConnExpired && x.Name == st.Client:
				old = cmp.Or(x.Serial, old)
			}
		}
	}
	if len(stale) > 8 {
		stale = stale[len(stale)-8:]
	}
	if len(stale) > 0 {
		st.Stale = stale
	}
	if st.Clock.IsZero() {
		st.Clock = e.clock(certs, old, st.Until.Sub(st.Since))
	}
}

// clock is a date on which the client's certificate and the CA were valid;
// zero when today is fine. serial is the certificate that was refused, if the
// log told.
func (e *emergency) clock(certs []pki.Cert, serial string, d time.Duration) time.Time {
	now := time.Now().UTC()
	c := certs[len(certs)-1]
	if serial != "" {
		for _, x := range certs {
			if strings.EqualFold(strings.TrimLeft(x.Serial, "0"), strings.TrimLeft(serial, "0")) {
				c = x
			}
		}
	}
	if c.NotAfter.After(now.Add(d)) {
		return time.Time{}
	}
	from, to := time.Time{}, c.NotAfter
	pkiPath := func(p ...string) string { return filepath.Join(append([]string{e.s.cfg.PKIDir}, p...)...) }
	for _, p := range []string{pkiPath("ca.crt"), pkiPath("certs_by_serial", c.Serial+".pem"), pkiPath("revoked", "certs_by_serial", c.Serial+".crt")} {
		if x := readCertFile(p); x != nil {
			if x.NotBefore.After(from) {
				from = x.NotBefore
			}
			if x.NotAfter.Before(to) {
				to = x.NotAfter
			}
		}
	}
	at := to.Add(-d - 24*time.Hour)
	if at.Before(from) {
		at = from.Add(time.Minute) // a short-lived certificate: from its start
	}
	return at.UTC().Truncate(time.Second)
}

func readCertFile(p string) *x509.Certificate {
	data, err := os.ReadFile(p)
	if err != nil {
		return nil
	}
	for {
		var b *pem.Block
		if b, data = pem.Decode(data); b == nil {
			return nil
		}
		if b.Type == "CERTIFICATE" {
			c, err := x509.ParseCertificate(b.Bytes)
			if err != nil {
				return nil
			}
			return c
		}
	}
}

// clientCerts are all certificates this client ever had, the current last.
func (e *emergency) clientCerts(ctx context.Context, name string) ([]pki.Cert, error) {
	p := e.s.PKI()
	if p == nil {
		return nil, nil
	}
	all, err := p.List(ctx)
	if err != nil {
		return nil, err
	}
	var out []pki.Cert
	for _, c := range all {
		if c.Name == name && c.Kind != pki.KindServer {
			out = append(out, c)
		}
	}
	return out, nil
}

// pickAddress: the client's static address, or a free one.
func (e *emergency) pickAddress(ctx context.Context, client string) (netip.Addr, bool, error) {
	fixed, err := e.s.staticIPs()
	if err != nil {
		return netip.Addr{}, false, err
	}
	srv, err := e.s.serverConf()
	if err != nil {
		return netip.Addr{}, false, err
	}
	if a, ok := fixed[client]; ok && srv.Subnet.Contains(a) {
		return a, true, nil
	}
	used, err := e.s.clientAddrs(ctx)
	if err != nil {
		return netip.Addr{}, false, err
	}
	a, err := ccdnet.FreeAddress(srv, used)
	if err != nil {
		return a, false, emError{http.StatusConflict, err.Error()}
	}
	return a, false, nil
}

// freePorts: one for OpenVPN (UDP and TCP), one for its management
// interface. The agent shares the VPN container's network.
func freePorts() (port, mgmt int, err error) {
	free := func(p int, udp bool) bool {
		l, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", p))
		if err != nil {
			return false
		}
		_ = l.Close()
		if udp {
			u, err := net.ListenPacket("udp4", fmt.Sprintf("0.0.0.0:%d", p))
			if err != nil {
				return false
			}
			_ = u.Close()
		}
		return true
	}
	for p := 21940; p < 22940; p++ {
		switch {
		case port == 0 && free(p, true):
			port = p
		case port != 0 && free(p, false):
			return port, p, nil
		}
	}
	return 0, 0, errors.New("no free port for emergency access")
}

func addSource(list []netip.Addr, a netip.Addr) []netip.Addr {
	if a = a.Unmap(); !a.Is4() {
		return list // the NAT rule is IPv4 only
	}
	list = append(slices.DeleteFunc(slices.Clone(list), func(x netip.Addr) bool { return x == a }), a)
	if len(list) > emSources {
		list = list[len(list)-emSources:]
	}
	return list
}

// addrPort reads "203.0.113.7:4711"; OpenVPN 2.7 puts the protocol in front
// in the client list ("udp4:203.0.113.7:4711").
func addrPort(s string) (netip.AddrPort, bool) {
	for _, p := range []string{"udp4:", "tcp4-server:", "tcp4:", "udp6:", "tcp6-server:", "tcp6:"} {
		s = strings.TrimPrefix(s, p)
	}
	ap, err := netip.ParseAddrPort(s)
	if err != nil {
		return ap, false
	}
	ap = netip.AddrPortFrom(ap.Addr().Unmap(), ap.Port())
	return ap, ap.Addr().Is4()
}

func hashOf(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

// tag makes names of devices and chains: short, and not matched by "tun+".
func (e *emergency) tag() string { return hashOf(e.s.id)[:6] }
func (e *emergency) dev() string { return "tde" + e.tag() }

// env is what the VPN container needs to know; it answers with its hash.
func (e *emergency) env(st *emState) string {
	clock := ""
	if !st.Clock.IsZero() {
		clock = st.Clock.UTC().Format("2006-01-02 15:04:05")
	}
	return fmt.Sprintf("SERVER_ID=%s\nTAG=%s\nDEV=%s\nADDRESS=%s\nPORT=%d\nCLOCK=%s\nUNTIL=%d\n",
		e.s.id, e.tag(), e.dev(), st.Address, st.Port, clock, st.Until.Unix())
}

// write puts st into the files, env last: it is what the container looks at.
func (e *emergency) write(st *emState, certs []pki.Cert) error {
	raw, err := os.ReadFile(e.s.conf.Path)
	if err != nil {
		return err
	}
	srv, err := e.s.serverConf()
	if err != nil {
		return err
	}
	if !srv.Subnet.IsValid() {
		return emError{http.StatusConflict, `server.conf has no "server" line`}
	}
	port, proto, ok := e.s.listen()
	if !ok || port == 0 {
		return emError{http.StatusConflict, "the server's port is not known from server.conf"}
	}
	blocked := map[string]bool{}
	for _, c := range certs {
		// "superseded": renewed. The device may well still have that one.
		if c.Status == pki.StatusRevoked && c.RevokeReason != "superseded" && !st.AllowRevoked {
			if n, ok := new(big.Int).SetString(c.Serial, 16); ok {
				blocked[n.String()] = true // the name OpenVPN looks for
			}
		}
	}
	for _, d := range []string{"", "ccd", "crl"} {
		if err := os.MkdirAll(e.path(d), 0o755); err != nil {
			return err
		}
	}
	for sn := range blocked {
		if err := os.WriteFile(e.path(filepath.Join("crl", sn)), nil, 0o644); err != nil {
			return err
		}
	}
	if old, err := os.ReadDir(e.path("crl")); err == nil {
		for _, f := range old {
			if !blocked[f.Name()] {
				_ = os.Remove(e.path(filepath.Join("crl", f.Name())))
			}
		}
	}
	mask := net.IP(net.CIDRMask(srv.Subnet.Bits(), 32)).String()
	state, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	stale := ""
	if len(st.Stale) > 0 {
		stale = strings.Join(st.Stale, "\n") + "\n"
	}
	for _, f := range []struct{ name, data string }{
		{filepath.Join("ccd", st.Client), fmt.Sprintf("ifconfig-push %s %s\n", st.Address, mask)},
		{"state.json", string(state) + "\n"},
		{"server.conf", e.config(st, string(raw), srv.ServerIP(), mask, proto)},
		{"rules", e.rules(st, srv.ServerIP(), port, proto)},
		{"stale", stale},
		{"env", e.env(st)},
	} {
		if cur, err := os.ReadFile(e.path(f.name)); err == nil && string(cur) == f.data {
			continue
		}
		if err := writeAtomic(e.path(f.name), []byte(f.data), 0o644); err != nil {
			return err
		}
	}
	return nil
}

// config is the second OpenVPN's: keys and transport as in server.conf,
// nothing else from it, so no scripts, plugins, logins or pushed routes.
// Paths are relative to the server's directory, as in server.conf.
func (e *emergency) config(st *emState, raw string, serverIP netip.Addr, mask, proto string) string {
	var b strings.Builder
	w := func(format string, a ...any) { fmt.Fprintf(&b, format+"\n", a...) }
	w("# Emergency access, written by trapdoor. Changes are overwritten.")
	w("mode server")
	w("tls-server")
	w("dev-type tun")
	w("dev %s", e.dev())
	switch proto {
	case serverconf.ProtoUDPTCP:
		w("proto udp")
		w("local * %d udp", st.Port)
		w("local * %d tcp-server", st.Port)
	case "tcp":
		w("port %d\nproto tcp-server", st.Port)
	default:
		w("port %d\nproto udp", st.Port)
	}
	w("topology subnet")
	w(`push "topology subnet"`)
	w("ifconfig %s %s", serverIP, mask)
	w("ifconfig-noexec\nroute-noexec") // the container sets the device up
	w("client-config-dir %s/ccd\nccd-exclusive", emDir)
	w(`push "route-gateway %s"`, serverIP)
	names := []string{"ca", "capath", "cert", "key", "pkcs12", "extra-certs", "dh", "ecdh-curve",
		"tls-auth", "tls-crypt", "tls-crypt-v2", "key-direction", "auth", "tun-mtu", "mssfix", "user", "group"}
	if proto == "udp" {
		names = append(names, "fragment")
	}
	for _, l := range serverconf.Keep(raw, names...) {
		w("%s", l)
	}
	w("persist-key\npersist-tun\nkeepalive 10 60\nverb 3")
	w("management 127.0.0.1 %d\nmanagement-log-cache 250", st.Mgmt)
	w("disable-dco")
	// Who: this client only.
	w("verify-x509-name %s name", st.Client)
	w("crl-verify %s/crl dir", emDir)
	// How: whatever an old device can do.
	w("tls-version-min 1.0\ntls-cert-profile insecure\ntls-cipher DEFAULT:@SECLEVEL=0")
	w("providers legacy default")
	w("data-ciphers AES-256-GCM:AES-128-GCM:?CHACHA20-POLY1305:AES-256-CBC:AES-192-CBC:AES-128-CBC:?BF-CBC")
	w("data-ciphers-fallback AES-256-CBC")
	w("compress migrate")
	return b.String()
}

// rules for iptables-restore --noflush; the container adds the jumps.
func (e *emergency) rules(st *emState, serverIP netip.Addr, port int, proto string) string {
	var b strings.Builder
	w := func(format string, a ...any) { fmt.Fprintf(&b, format+"\n", a...) }
	c := "TDE-" + e.tag()
	protos := strings.Split(proto, "+")
	w("*nat\n:%s - [0:0]\n:%s-S - [0:0]", c, c)
	half := ""
	if st.Shared {
		half = " -m statistic --mode random --probability 0.5"
	}
	for _, a := range st.Sources {
		for _, p := range protos {
			w("-A %s -s %s/32 -p %s -m %s --dport %d%s -j REDIRECT --to-ports %d", c, a, p, p, port, half, st.Port)
		}
	}
	// The device sees every visitor as the server, which it has a route to.
	w("-A %s-S -o %s -j SNAT --to-source %s", c, e.dev(), serverIP)
	w("COMMIT\n*filter\n:%s-I - [0:0]\n:%s-F - [0:0]", c, c)
	for _, x := range []string{"I", "F"} { // answers only
		w("-A %s-%s -i %s -m conntrack --ctstate ESTABLISHED,RELATED -j ACCEPT", c, x, e.dev())
		w("-A %s-%s -i %s -j DROP", c, x, e.dev())
	}
	for _, p := range protos { // the port itself is closed to everybody else
		w("-A %s-I -p %s -m %s --dport %d -m conntrack ! --ctstate DNAT -j DROP", c, p, p, st.Port)
	}
	w("COMMIT")
	return b.String()
}

// WatchEmergency keeps emergency access going on every OpenVPN server that
// has it, and ends it in time.
func (h *Host) WatchEmergency(ctx context.Context) {
	t := time.NewTicker(emEvery)
	defer t.Stop()
	for {
		for _, b := range h.list() {
			if s, ok := b.(*Server); ok {
				s.emergency().tick(ctx)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
