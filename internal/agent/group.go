package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/shuricksumy/trapdoor/internal/api"
	"github.com/shuricksumy/trapdoor/internal/firewall"
	"github.com/shuricksumy/trapdoor/internal/httpx"
	"github.com/shuricksumy/trapdoor/internal/ovpn"
	"github.com/shuricksumy/trapdoor/internal/pki"
	"github.com/shuricksumy/trapdoor/internal/serverconf"
	"github.com/shuricksumy/trapdoor/internal/setup"
)

// A server group is several OpenVPN servers with the same clients. The web
// process keeps the group; the agents do not know of each other. The main
// server has the CA and gives its state (GET …/group/state); a member takes
// it (PUT …/group/state) and lets nobody else change its clients.

// maxGroupBytes bounds a state: some thousand clients.
const maxGroupBytes = 64 << 20

func (s *Server) registerGroupRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /group", s.handleGroup)
	mux.HandleFunc("GET /group/state", s.handleGroupState)
	mux.HandleFunc("PUT /group/state", s.handleSetGroupState)
	mux.HandleFunc("GET /group/seed", s.handleGroupSeed)
	mux.HandleFunc("POST /group/join", s.handleGroupJoin)
}

// member returns the PKI when the server is a member of a group.
func (s *Server) member() (*pki.Store, bool) {
	st, ok := s.PKI().(*pki.Store)
	return st, ok && st.IsMember()
}

// ofMain are the paths whose changes belong to the group's main server.
var ofMain = regexp.MustCompile(`^/(certs|named-networks|cert-defaults|pki|firewall|client-template|crl|emergency)(/|$)`)

// guardMember refuses changes on a member that the next state would undo.
func (s *Server) guardMember(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && ofMain.MatchString(r.URL.Path) && !strings.HasSuffix(r.URL.Path, "/sessions") {
			if _, ok := s.member(); ok {
				httpx.WriteError(w, http.StatusConflict, pki.ErrMember.Error())
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) groupHashPath() string {
	return filepath.Join(s.cfg.OpenVPNDir, "trapdoor-group.hash")
}

func (s *Server) handleGroup(w http.ResponseWriter, _ *http.Request) {
	var out api.GroupInfo
	if _, ok := s.member(); ok {
		out.Member = true
		if data, err := os.ReadFile(s.groupHashPath()); err == nil {
			out.Hash = strings.TrimSpace(string(data))
		}
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

// groupState collects the main server's state.
func (s *Server) groupState(ctx context.Context) (api.GroupState, error) {
	var st api.GroupState
	store, ok := s.PKI().(*pki.Store)
	if !ok {
		return st, errors.New("the server is not set up yet")
	}
	if store.IsMember() {
		return st, pki.ErrMember
	}
	sub := s.subnet()
	if !sub.IsValid() {
		return st, errors.New("server.conf has no VPN subnet")
	}
	st.Subnet = sub.String()
	snap, err := store.Snapshot(ctx)
	if err != nil {
		return st, err
	}
	st.PKI = api.GroupPKI(snap)
	raw, err := os.ReadFile(s.conf.Path)
	if err != nil {
		return st, err
	}
	for _, f := range []struct {
		name string
		dst  *[]byte
	}{{"cert", &st.ServerCert}, {"key", &st.ServerKey}} {
		p := s.confFile(string(raw), f.name)
		if p == "" {
			return st, fmt.Errorf("server.conf names no %s file", f.name)
		}
		if *f.dst, err = os.ReadFile(p); err != nil {
			return st, err
		}
	}
	if st.CCD, err = s.ccd.All(); err != nil {
		return st, err
	}
	s.fwMu.Lock()
	p, saved, err := s.loadPolicy()
	s.fwMu.Unlock()
	if err != nil {
		return st, err
	}
	if saved {
		st.Firewall = &p
	}
	data, err := json.Marshal(st)
	if err != nil {
		return st, err
	}
	sum := sha256.Sum256(data)
	st.Hash = hex.EncodeToString(sum[:])
	return st, nil
}

// confFile is the file a directive of server.conf names.
func (s *Server) confFile(raw, name string) string {
	for _, l := range strings.Split(raw, "\n") {
		if f := strings.Fields(l); len(f) >= 2 && f[0] == name {
			p := strings.Trim(f[1], `"`)
			if !filepath.IsAbs(p) {
				p = filepath.Join(s.cfg.OpenVPNDir, p)
			}
			return p
		}
	}
	return ""
}

func (s *Server) handleGroupState(w http.ResponseWriter, r *http.Request) {
	st, err := s.groupState(r.Context())
	if err != nil {
		httpx.WriteError(w, http.StatusConflict, err.Error())
		return
	}
	httpx.WriteJSON(w, http.StatusOK, st)
}

func (s *Server) handleGroupSeed(w http.ResponseWriter, _ *http.Request) {
	if _, ok := s.member(); ok || s.PKI() == nil {
		httpx.WriteError(w, http.StatusConflict, "only a server with its own CA can be the main server of a group")
		return
	}
	seed, err := s.groupSeed()
	if err != nil {
		httpx.WriteError(w, http.StatusConflict, err.Error())
		return
	}
	httpx.WriteJSON(w, http.StatusOK, seed)
}

func (s *Server) groupSeed() (api.GroupSeed, error) {
	raw, err := os.ReadFile(s.conf.Path)
	if err != nil {
		return api.GroupSeed{}, err
	}
	out := api.GroupSeed{ServerConf: string(raw)}
	sc, err := s.settings()
	if err != nil {
		return out, err
	}
	out.Topology = sc.Topology
	tls, err := ovpn.DetectTLS(raw, s.cfg.OpenVPNDir)
	if err != nil {
		return out, err
	}
	out.TLSMode = string(tls.Mode)
	if tls.Mode != ovpn.TLSNone {
		if out.TLSKey, err = tls.Key(); err != nil {
			return out, err
		}
	}
	if p := s.confFile(string(raw), "dh"); p != "" && filepath.Base(p) != "none" {
		if out.DH, err = os.ReadFile(p); err != nil {
			return out, err
		}
	}
	return out, nil
}

func decodeGroup(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxGroupBytes)).Decode(v); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return false
	}
	return true
}

func (s *Server) handleSetGroupState(w http.ResponseWriter, r *http.Request) {
	var st api.GroupState
	if !decodeGroup(w, r, &st) {
		return
	}
	store, ok := s.member()
	if !ok {
		httpx.WriteError(w, http.StatusConflict, "this server is not a member of a group")
		return
	}
	if err := s.takeState(r.Context(), store, st, s.subnet()); err != nil {
		s.log.Warn("group: the clients were not taken over", "err", err)
		httpx.WriteError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	httpx.WriteJSON(w, http.StatusOK, api.GroupInfo{Member: true, Hash: st.Hash})
}

// movedState is a state with its addresses in the member's subnet.
type movedState struct {
	ccd    map[string]string
	policy *firewall.Policy
}

func moveState(st api.GroupState, to netip.Prefix) (movedState, error) {
	from, err := netip.ParsePrefix(st.Subnet)
	if err != nil {
		return movedState{}, fmt.Errorf("the main server's subnet: %w", err)
	}
	out := movedState{ccd: make(map[string]string, len(st.CCD))}
	for name, data := range st.CCD {
		if !pki.ValidName(name) {
			return out, fmt.Errorf("%w: %q", pki.ErrInvalidName, name)
		}
		if out.ccd[name], err = moveCCD(data, from, to); err != nil {
			return out, fmt.Errorf("%s: %w", name, err)
		}
	}
	if st.Firewall != nil {
		p := *st.Firewall
		p.Rules = append([]firewall.Rule{}, p.Rules...)
		for i := range p.Rules {
			if p.Rules[i].To, err = moveNet(p.Rules[i].To, from, to); err != nil {
				return out, fmt.Errorf("access rules: %w", err)
			}
		}
		firewall.Normalize(&p)
		if err := firewall.Validate(p, pki.ValidName); err != nil {
			return out, fmt.Errorf("access rules: %w", err)
		}
		out.policy = &p
	}
	return out, nil
}

// moveCCD moves the addresses of a client's file; comments (name, two-factor
// keys) stay as they are.
func moveCCD(data string, from, to netip.Prefix) (string, error) {
	lines := strings.Split(data, "\n")
	for i, l := range lines {
		t := strings.TrimSpace(l)
		if t == "" || t[0] == '#' || t[0] == ';' {
			continue
		}
		moved, err := serverconf.MoveAddrs(l, from, to)
		if err != nil {
			return "", err
		}
		if f := strings.Fields(moved); len(f) == 3 && f[0] == "ifconfig-push" && f[2] == serverconf.MaskOf(from) {
			moved = strings.Join([]string{f[0], f[1], serverconf.MaskOf(to)}, " ")
		}
		lines[i] = moved
	}
	return strings.Join(lines, "\n"), nil
}

// moveNet moves a rule's destination: the VPN network itself, or a network
// or address in it.
func moveNet(s string, from, to netip.Prefix) (string, error) {
	if p, err := netip.ParsePrefix(s); err == nil {
		if p.Masked() == from.Masked() {
			return to.Masked().String(), nil
		}
		if p.Bits() > from.Bits() && from.Contains(p.Addr()) {
			a, err := serverconf.MoveAddr(p.Addr(), from, to)
			return netip.PrefixFrom(a, p.Bits()).String(), err
		}
		return s, nil
	}
	return serverconf.MoveAddrs(s, from, to)
}

// takeState makes st the member's clients. Everything is checked before
// anything is written; the CRL is written first.
func (s *Server) takeState(ctx context.Context, store *pki.Store, st api.GroupState, sub netip.Prefix) error {
	if !sub.IsValid() {
		return errors.New("server.conf has no VPN subnet")
	}
	mv, err := moveState(st, sub)
	if err != nil {
		return err
	}
	s.filesMu.Lock()
	err = store.Replace(ctx, pki.Snapshot(st.PKI))
	s.filesMu.Unlock()
	if err != nil {
		return err
	}
	if err := s.writeServerCert(st); err != nil {
		return err
	}
	have, err := s.ccd.All()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.cfg.CCDDir, 0o755); err != nil {
		return err
	}
	for name := range have {
		if _, ok := mv.ccd[name]; !ok {
			if err := s.ccd.Remove(name); err != nil {
				return err
			}
		}
	}
	for name, data := range mv.ccd {
		if err := s.ccd.Edit(name, func(string) (string, error) { return data, nil }); err != nil {
			return err
		}
	}
	if mv.policy != nil && s.firewallMode() != FirewallOff {
		data, _ := json.MarshalIndent(mv.policy, "", "  ")
		s.fwMu.Lock()
		err := writeAtomic(s.fwPath("json"), append(data, '\n'), 0o600)
		s.fwMu.Unlock()
		if err != nil {
			return err
		}
		if rules, active, ok := s.rulesNow(); !ok || rules != active {
			s.refreshFirewall(ctx)
		}
	}
	s.syncClientFiles(ctx) // disconnects who was revoked
	return writeAtomic(s.groupHashPath(), []byte(st.Hash+"\n"), 0o644)
}

// writeServerCert keeps the group's server certificate next to server.conf;
// a renewed one is used from OpenVPN's next start, as on the main server.
func (s *Server) writeServerCert(st api.GroupState) error {
	for _, f := range []struct {
		name string
		data []byte
		perm os.FileMode
	}{{"group-server.key", st.ServerKey, 0o600}, {"group-server.crt", st.ServerCert, 0o644}} {
		p := filepath.Join(s.cfg.OpenVPNDir, f.name)
		if old, err := os.ReadFile(p); err == nil && string(old) == string(f.data) {
			continue
		}
		if err := writeAtomic(p, f.data, f.perm); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) handleGroupJoin(w http.ResponseWriter, r *http.Request) {
	var req api.GroupJoin
	if !decodeGroup(w, r, &req) {
		return
	}
	res, status, err := s.joinGroup(r.Context(), req)
	if err != nil {
		s.log.Error("group: not joined", "err", err)
		httpx.WriteError(w, status, err.Error())
		return
	}
	s.log.Info("group: this server now has the clients of the main server", "clients", len(req.State.CCD), "subnet", req.Subnet, "running", res.Running)
	httpx.WriteJSON(w, http.StatusOK, res)
}

func (s *Server) joinGroup(ctx context.Context, req api.GroupJoin) (api.SetupResult, int, error) {
	fail := func(status int, err error) (api.SetupResult, int, error) { return api.SetupResult{}, status, err }
	to, err := netip.ParsePrefix(req.Subnet)
	if err != nil || !to.Addr().Is4() || to != to.Masked() || to.Bits() < 8 || to.Bits() > 29 || !to.Addr().IsPrivate() {
		return fail(http.StatusBadRequest, errors.New("the VPN network must be a private IPv4 network like 10.9.0.0/24"))
	}
	from, err := netip.ParsePrefix(req.State.Subnet)
	if err != nil {
		return fail(http.StatusBadRequest, errors.New("the main server's subnet is missing"))
	}
	if from.Overlaps(to) {
		return fail(http.StatusConflict, fmt.Errorf("%s overlaps the main server's network %s: each server of a group needs its own", to, from))
	}
	for _, u := range s.usedSubnets() {
		if u.Overlaps(to) {
			return fail(http.StatusConflict, fmt.Errorf("%s overlaps %s, used by another server on this node", to, u))
		}
	}
	if s.extra != nil && (req.Port != s.extra.Port || req.Proto != s.extra.Proto) {
		return fail(http.StatusBadRequest, fmt.Errorf("this server listens on %s %d, chosen when it was added", strings.ToUpper(s.extra.Proto), s.extra.Port))
	}
	if p := s.cfg.SetupPort; p != 0 && req.Port != p {
		return fail(http.StatusBadRequest, fmt.Errorf("OpenVPN must listen on port %d: the container publishes only that port", p))
	}
	if p := s.cfg.SetupProto; p != "" && req.Proto != p {
		return fail(http.StatusBadRequest, fmt.Errorf("the container publishes %s only", strings.ToUpper(p)))
	}
	if _, err := moveState(req.State, to); err != nil {
		return fail(http.StatusBadRequest, err)
	}

	s.restartMu.Lock()
	defer s.restartMu.Unlock()
	if s.PKI() != nil || s.setupStatus(ctx).HasServerConf {
		return fail(http.StatusConflict, errors.New("this server is set up already; only a new one can join a group"))
	}
	conf, err := s.memberConf(req, from, to)
	if err != nil {
		return fail(http.StatusConflict, err)
	}
	dir := s.cfg.OpenVPNDir
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fail(http.StatusInternalServerError, err)
	}
	if s.cfg.MgmtPassword != "" {
		if err := os.WriteFile(filepath.Join(dir, "management.pw"), []byte(s.cfg.MgmtPassword+"\n"), 0o600); err != nil {
			return fail(http.StatusInternalServerError, err)
		}
	}
	for name, data := range map[string][]byte{"group-tls.key": req.Seed.TLSKey, "group-dh.pem": req.Seed.DH} {
		if len(data) > 0 {
			if err := writeAtomic(filepath.Join(dir, name), data, 0o600); err != nil {
				return fail(http.StatusInternalServerError, err)
			}
		}
	}
	if err := s.writeServerCert(req.State); err != nil {
		return fail(http.StatusInternalServerError, err)
	}
	store, err := pki.CreateMember(s.cfg.PKIDir, pki.Snapshot(req.State.PKI), pki.Options{CRLCopies: s.cfg.CRLCopies})
	if err != nil {
		return fail(http.StatusUnprocessableEntity, err)
	}
	// Not a member before the configuration is there: a failed try can be repeated.
	undo := func() { pki.RemoveMember(s.cfg.PKIDir) }
	if err := os.MkdirAll(s.cfg.CCDDir, 0o755); err != nil {
		undo()
		return fail(http.StatusInternalServerError, err)
	}
	if problems := serverconf.Check(ctx, conf, dir, s.cfg.OpenVPNBin); serverconf.HasErrors(problems) {
		undo()
		var msgs []string
		for _, p := range problems {
			if p.Error {
				msgs = append(msgs, p.Message)
			}
		}
		return fail(http.StatusUnprocessableEntity, fmt.Errorf("the main server's settings do not work here: %s", strings.Join(msgs, "; ")))
	}
	s.setPKI(store)
	if err := s.takeState(ctx, store, req.State, to); err != nil {
		s.setPKI(nil)
		undo()
		return fail(http.StatusInternalServerError, err)
	}
	if _, err := s.conf.Write(conf, serverconf.Version("")); err != nil {
		s.setPKI(nil)
		undo()
		return fail(http.StatusInternalServerError, err)
	}
	res := api.SetupResult{ServerConf: conf}
	wctx, cancel := context.WithTimeout(ctx, s.setupWait())
	defer cancel()
	if v, err := s.waitForOpenVPN(wctx, s.setupWait()); err == nil {
		s.conf.MarkRunning(conf)
		res.Running, res.OpenVPNVersion, res.Message = true, v, "OpenVPN is running."
	} else {
		res.Message = "The configuration is written, but OpenVPN does not answer yet."
	}
	return res, http.StatusOK, nil
}

// memberConf is the main server's server.conf with this server's paths, port
// and subnet.
func (s *Server) memberConf(req api.GroupJoin, from, to netip.Prefix) (string, error) {
	p, err := s.setupPaths(setup.Request{})
	if err != nil {
		return "", err
	}
	if s.cfg.MgmtPassword != "" {
		p.Management += " management.pw"
	}
	set := map[string][]string{
		"ca": {"ca " + p.CA}, "cert": {"cert group-server.crt"}, "key": {"key group-server.key"},
		"crl-verify": {"crl-verify " + p.CRL}, "client-config-dir": {"client-config-dir " + p.CCD},
		"management": {"management " + p.Management}, "dev-type": nil,
		"tls-crypt-v2": {"tls-crypt-v2 group-tls.key"}, "tls-crypt": {"tls-crypt group-tls.key"}, "tls-auth": {"tls-auth group-tls.key 0"},
		"status": nil, "log": nil, "log-append": nil, "ifconfig-pool-persist": nil, "cd": nil, "daemon": nil, "writepid": nil,
		"user": nil, "group": nil,
	}
	if p.Dev == "" || p.Dev == "tun" {
		set["dev"] = []string{"dev tun"}
	} else {
		set["dev"] = []string{"dev " + p.Dev, "dev-type tun"}
	}
	if p.Group != "" {
		set["user"], set["group"] = []string{"user nobody"}, []string{"group " + p.Group}
	}
	if len(req.Seed.DH) > 0 {
		set["dh"] = []string{"dh group-dh.pem"}
	}
	if strings.Contains(req.Seed.ServerConf, " auth-verify ") {
		set["auth-user-pass-verify"] = []string{fmt.Sprintf(`auth-user-pass-verify "%s" via-file`, p.AuthVerify)}
	}
	conf, err := serverconf.ForMember(req.Seed.ServerConf, from, to, set)
	if err != nil {
		return "", err
	}
	sc := serverconf.ParseDefault(conf, req.Seed.Topology)
	sc.Port, sc.Proto, sc.Subnet = req.Port, req.Proto, to.String()
	return serverconf.Apply(conf, sc), nil
}
