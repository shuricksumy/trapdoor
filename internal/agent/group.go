package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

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
	mux.HandleFunc("POST /group/join", s.handleGroupJoin)
	mux.HandleFunc("POST /group/leave", s.handleGroupLeave)
}

// member returns the PKI when the server is a member of a group.
func (s *Server) member() (*pki.Store, bool) {
	st, ok := s.PKI().(*pki.Store)
	return st, ok && st.IsMember()
}

// ofMain are the paths whose changes belong to the group's main server.
var ofMain = regexp.MustCompile(`^/(server/config$|certs|named-networks|cert-defaults|pki|firewall|client-template|crl|emergency)(/|$)`)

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

// groupFile is what a member remembers of the last state (trapdoor-group.json).
type groupFile struct {
	Hash        string `json:"hash"`
	Subnet      string `json:"subnet"` // its own when the addresses were moved
	ConfigError string `json:"config_error,omitempty"`
	// Rules the settings were taken over with; after an update, or a change of
	// TD_GROUP_CUSTOM_CONFIG, they are asked for again.
	Rules string `json:"rules,omitempty"`
}

// groupRules is raised when a member takes over server.conf differently.
const groupRules = 2

func (s *Server) groupRules() string {
	return fmt.Sprintf("%d custom=%t", groupRules, s.cfg.GroupCustom)
}

func (s *Server) groupFilePath() string {
	return filepath.Join(s.cfg.OpenVPNDir, "trapdoor-group.json")
}

func (s *Server) groupInfo() api.GroupInfo {
	if _, ok := s.member(); !ok {
		return api.GroupInfo{}
	}
	out := api.GroupInfo{Member: true, RestartPending: s.conf.Pending()}
	var f groupFile
	if data, err := os.ReadFile(s.groupFilePath()); err == nil && json.Unmarshal(data, &f) == nil && f.Subnet == s.subnet().String() {
		out.Hash, out.ConfigError = f.Hash, f.ConfigError
		if f.Rules != s.groupRules() {
			out.Hash = ""
		}
	}
	return out
}

func (s *Server) handleGroup(w http.ResponseWriter, _ *http.Request) {
	httpx.WriteJSON(w, http.StatusOK, s.groupInfo())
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
	if st.Seed, err = s.groupSeed(); err != nil {
		return st, err
	}
	s.seedCA(&st.Seed, st.PKI.CA)
	st.Seed.Custom = serverconf.HasCustom(st.Seed.ServerConf)
	data, err := json.Marshal(st)
	if err != nil {
		return st, err
	}
	sum := sha256.Sum256(data)
	st.Hash = hex.EncodeToString(sum[:])
	return st, nil
}

// caPrints are the fingerprints of the certificates server.conf's ca file
// has; none when it cannot be read or "capath" names a folder of them.
func (s *Server) caPrints(raw string) []string {
	file, capath := "", false
	serverconf.Directives(raw, func(name string, args []string) {
		capath = capath || name == "capath"
		if name == "ca" && len(args) > 0 {
			file = args[0] // the last one counts
		}
	})
	if file == "" || capath {
		return nil
	}
	if !filepath.IsAbs(file) {
		file = filepath.Join(s.cfg.OpenVPNDir, file)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return nil
	}
	return certPrints(data)
}

// certPrints are the fingerprints of the certificates in data, sorted.
func certPrints(data []byte) []string {
	var out []string
	for _, c := range pemBlocks(data) {
		sum := sha256.Sum256(c)
		out = append(out, hex.EncodeToString(sum[:]))
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// seedCA notes in the seed when clients need a certificate that is not from
// trapdoor's CA.
func (s *Server) seedCA(seed *api.GroupSeed, own []byte) {
	have := s.caPrints(seed.ServerConf)
	if len(have) > 0 && slices.Equal(have, certPrints(own)) {
		return
	}
	seed.OutsideCA, seed.TrustedCAs = true, have
	serverconf.Directives(seed.ServerConf, func(name string, args []string) {
		if name == "crl-verify" && len(args) > 1 && args[1] == "dir" {
			seed.OutsideCRL = true
		}
	})
	for _, c := range s.crls() {
		seed.OutsideCRL = seed.OutsideCRL || !c.Own
	}
}

// onlyOutsideCA reports whether no certificate of trapdoor's is accepted.
func (s *Server) onlyOutsideCA() bool {
	own := s.caCert()
	if own == nil {
		return false
	}
	raw, err := os.ReadFile(s.conf.Path)
	if err != nil {
		return false
	}
	sum := sha256.Sum256(own.Raw)
	have := s.caPrints(string(raw))
	return len(have) > 0 && !slices.Contains(have, hex.EncodeToString(sum[:]))
}

// outsideCA checks the main server's outside CA on this node, whose admin
// keeps the files of that CA here. set loses the lines that stay as they are.
func outsideCA(st api.GroupState, set map[string][]string, allowed bool) error {
	seed := st.Seed
	switch {
	case !allowed:
		return errors.New("the main server trusts a CA that is not trapdoor's, and this node does not allow that. " +
			"Put the files of that CA on the node, then set TD_GROUP_CUSTOM_CONFIG=on for the node's agent")
	case len(seed.TrustedCAs) == 0:
		return errors.New("the certificates of the main server's CA are not known: it needs one \"ca\" file that its agent can read (not \"capath\"), and its node needs the same version of trapdoor as this one")
	}
	for _, c := range certPrints(st.PKI.CA) {
		if slices.Contains(seed.TrustedCAs, c) {
			return errors.New("the main server's \"ca\" file has trapdoor's CA and others: a group needs either only trapdoor's or only outside ones, or it is not clear who is revoked")
		}
	}
	delete(set, "ca")
	if seed.OutsideCRL {
		delete(set, "crl-verify")
	}
	return nil
}

// checkOutsideCA: the files of the outside CA are here, too, and the same.
func (s *Server) checkOutsideCA(conf string, seed api.GroupSeed) error {
	if err := s.checkCA(conf, seed); err != nil {
		return err
	}
	return s.checkCRL(conf, seed)
}

func (s *Server) checkCA(conf string, seed api.GroupSeed) error {
	have := s.caPrints(conf)
	if len(have) == 0 {
		return errors.New("the file of the \"ca\" line is missing on this node, or has no certificate")
	}
	if !slices.Equal(have, seed.TrustedCAs) {
		return errors.New("the file of the \"ca\" line has other certificates on this node than on the main server")
	}
	return nil
}

func (s *Server) checkCRL(conf string, seed api.GroupSeed) error {
	if !seed.OutsideCRL {
		return nil
	}
	_, files := serverconf.CRLFiles(conf, s.cfg.OpenVPNDir)
	for _, f := range files {
		for _, c := range append([]string{filepath.Join(s.cfg.PKIDir, "crl.pem")}, s.cfg.CRLCopies...) {
			if filepath.Clean(f) == filepath.Clean(c) {
				return fmt.Errorf("crl-verify: trapdoor writes its own list of revoked clients to %s here; keep the one of your CA in another file", f)
			}
		}
	}
	if bad := serverconf.CheckCRLs(conf, s.cfg.OpenVPNDir); len(bad) > 0 {
		return errors.New(strings.Join(bad, "; "))
	}
	return nil
}

// pemBlocks are the certificates in data.
func pemBlocks(data []byte) [][]byte {
	var out [][]byte
	for b, rest := pem.Decode(data); b != nil; b, rest = pem.Decode(rest) {
		if b.Type == "CERTIFICATE" {
			out = append(out, b.Bytes)
		}
	}
	return out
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
	// The clients first: settings that do not work here must not keep a
	// revoked client connected.
	f := groupFile{Hash: st.Hash, Subnet: s.subnet().String()}
	if err := s.takeConf(r.Context(), st); err != nil {
		f.ConfigError = err.Error()
		if s.groupInfo().ConfigError != f.ConfigError { // it is tried again every 30 seconds
			s.log.Warn("group: the main server's settings were not taken over", "err", err)
		}
	}
	if err := s.writeGroupFile(f); err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	httpx.WriteJSON(w, http.StatusOK, s.groupInfo())
}

func (s *Server) writeGroupFile(f groupFile) error {
	f.Rules = s.groupRules()
	data, err := json.Marshal(f)
	if err != nil {
		return err
	}
	return writeAtomic(s.groupFilePath(), append(data, '\n'), 0o644)
}

// takeConf follows the main server's settings; port and network stay this
// server's. They are used from the next restart.
func (s *Server) takeConf(ctx context.Context, st api.GroupState) error {
	from, err := netip.ParsePrefix(st.Subnet)
	if err != nil {
		return err
	}
	cur, version, err := s.conf.Read()
	if err != nil {
		return err
	}
	own, err := s.settings()
	if err != nil {
		return err
	}
	to := s.subnet()
	proto := strings.TrimRight(serverconf.ParseDefault(st.Seed.ServerConf, st.Seed.Topology).Proto, "46")
	if p := s.cfg.SetupProto; p != "" && proto != p && proto != serverconf.ProtoUDPTCP {
		return fmt.Errorf("the main server uses %s, the container here publishes %s only", strings.ToUpper(proto), strings.ToUpper(p))
	}
	conf, err := s.memberConf(api.GroupJoin{Port: own.Port, Proto: proto, Subnet: to.String(), State: st}, from, to)
	if err != nil {
		return err
	}
	if conf != cur {
		if err := s.checkMemberConf(ctx, conf); err != nil {
			return err
		}
	}
	if err := s.writeSeedFiles(st.Seed); err != nil {
		return err
	}
	if conf == cur {
		return nil
	}
	_, err = s.conf.Write(conf, version)
	return err
}

// checkMemberConf asks OpenVPN here about the main server's settings.
func (s *Server) checkMemberConf(ctx context.Context, conf string) error {
	var msgs []string
	for _, p := range serverconf.Check(ctx, conf, s.cfg.OpenVPNDir, s.cfg.OpenVPNBin) {
		if p.Error {
			msgs = append(msgs, p.Message)
		}
	}
	if len(msgs) > 0 {
		return fmt.Errorf("the main server's settings do not work here: %s", strings.Join(msgs, "; "))
	}
	return nil
}

func (s *Server) writeSeedFiles(seed api.GroupSeed) error {
	for name, data := range map[string][]byte{"group-tls.key": seed.TLSKey, "group-dh.pem": seed.DH} {
		p := filepath.Join(s.cfg.OpenVPNDir, name)
		if old, err := os.ReadFile(p); len(data) == 0 || err == nil && string(old) == string(data) {
			continue
		}
		if err := writeAtomic(p, data, 0o600); err != nil {
			return err
		}
	}
	return nil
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
	return nil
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
	both := req.Proto == serverconf.ProtoUDPTCP // both on the port, whichever was chosen
	if s.extra != nil && (req.Port != s.extra.Port || req.Proto != s.extra.Proto && !both) {
		return fail(http.StatusBadRequest, fmt.Errorf("this server listens on %s %d, chosen when it was added", strings.ToUpper(s.extra.Proto), s.extra.Port))
	}
	if p := s.cfg.SetupPort; p != 0 && req.Port != p {
		return fail(http.StatusBadRequest, fmt.Errorf("OpenVPN must listen on port %d: the container publishes only that port", p))
	}
	if p := s.cfg.SetupProto; p != "" && req.Proto != p && !both {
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
	if err := s.writeSeedFiles(req.State.Seed); err != nil {
		return fail(http.StatusInternalServerError, err)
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
	if err := s.checkMemberConf(ctx, conf); err != nil {
		undo()
		return fail(http.StatusUnprocessableEntity, err)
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
	if err := s.writeGroupFile(groupFile{Hash: req.State.Hash, Subnet: to.String()}); err != nil {
		s.log.Warn("group: state not noted", "err", err) // it is sent again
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

// groupNeeds says what this node has to have for the main server's settings,
// with the checks that memberConf makes.
func (s *Server) groupNeeds(st api.GroupState) api.GroupNeeds {
	seed := st.Seed
	out := api.GroupNeeds{Custom: serverconf.HasCustom(seed.ServerConf), OutsideCA: seed.OutsideCA, Allowed: s.cfg.GroupCustom, Files: []api.GroupFile{}, LeftOut: s.notTaken(seed.ServerConf)}
	from, err := netip.ParsePrefix(st.Subnet)
	if err != nil {
		out.Problem = "the main server's subnet is missing"
		return out
	}
	conf, err := s.memberLines(st, from, from, true)
	if err != nil {
		out.Problem = err.Error()
		return out
	}
	if seed.OutsideCA {
		why := map[string]error{"ca": s.checkCA(conf, seed), "crl-verify": s.checkCRL(conf, seed)}
		last := map[string]string{} // the last line of each counts
		serverconf.Directives(conf, func(name string, args []string) {
			if len(args) > 0 {
				last[name] = args[0]
			}
		})
		for _, name := range []string{"ca", "crl-verify"} {
			if last[name] == "" || name == "crl-verify" && !seed.OutsideCRL {
				continue
			}
			f := api.GroupFile{Directive: name, Path: last[name]}
			if why[name] != nil {
				f.Problem = strings.TrimPrefix(why[name].Error(), name+": ")
			}
			out.Files = append(out.Files, f)
		}
	}
	for _, n := range serverconf.Needs(conf, s.cfg.OpenVPNDir) {
		out.Files = append(out.Files, api.GroupFile{Directive: n.Name, Path: n.Path, Problem: n.Problem})
	}
	// The folder of a server that is still to be added must not exist yet, so
	// nothing can be put there beforehand.
	if _, err := os.Stat(s.cfg.OpenVPNDir); s.extra != nil && errors.Is(err, fs.ErrNotExist) {
		for i, f := range out.Files {
			if f.Path != "" && !filepath.IsAbs(f.Path) {
				out.Files[i].Problem = "use the full path in the main server's server.conf: this server is new and has no folder yet"
			}
		}
	}
	out.Ready = (out.Allowed || !out.Custom && !out.OutsideCA) && !slices.ContainsFunc(out.Files, func(f api.GroupFile) bool { return f.Problem != "" })
	return out
}

// handleGroupCheck answers what a server of this node needs to follow a main
// server; nothing is changed.
func (h *Host) handleGroupCheck(w http.ResponseWriter, r *http.Request) {
	var req api.GroupCheck
	if !decodeGroup(w, r, &req) {
		return
	}
	var s *Server
	if req.Server != "" {
		m, ok := h.get(req.Server)
		if s, _ = m.b.(*Server); !ok || s == nil {
			httpx.WriteError(w, http.StatusBadRequest, "no OpenVPN server "+req.Server)
			return
		}
	} else {
		h.mu.RLock()
		base := h.ovpn
		h.mu.RUnlock()
		if base == nil || base.OpenVPNServersDir == "" || !validOVPNID(req.ID) {
			httpx.WriteError(w, http.StatusBadRequest, "this node cannot add an OpenVPN server "+req.ID)
			return
		}
		s = newOpenVPNServer(*base, h.log, ovpnState{ID: req.ID, Mgmt: base.MgmtAddr}, nil)
	}
	httpx.WriteJSON(w, http.StatusOK, s.groupNeeds(req.State))
}

// leftOut are the lines a member never takes over: trapdoor runs OpenVPN in
// the foreground, in its folder, and reads its log and state itself.
var leftOut = []string{"status", "log", "log-append", "cd", "daemon", "writepid"}

// poolFile is where OpenVPN remembers the clients' addresses; a member that
// takes custom lines has its own.
const poolFile = "ifconfig-pool-persist"

// notTaken names the lines of raw that a member leaves out.
func (s *Server) notTaken(raw string) []string {
	var out []string
	serverconf.Directives(raw, func(name string, _ []string) {
		if (slices.Contains(leftOut, name) || name == "local" || name == poolFile && !s.cfg.GroupCustom) && !slices.Contains(out, name) {
			out = append(out, name)
		}
	})
	return out
}

var plainWord = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)

// quoted are the arguments as server.conf has to have them.
func quoted(args []string) []string {
	out := slices.Clone(args)
	for i, a := range out {
		if !plainWord.MatchString(a) {
			out[i] = `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(a) + `"`
		}
	}
	return out
}

// memberLines is the main server's server.conf with this server's paths.
func (s *Server) memberLines(st api.GroupState, from, to netip.Prefix, allowed bool) (string, error) {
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
		"user": nil, "group": nil,
	}
	for _, name := range leftOut {
		set[name] = nil
	}
	// Only the file is the member's: a direction or force-cookie stays.
	serverconf.Directives(st.Seed.ServerConf, func(name string, args []string) {
		if (name == "tls-crypt-v2" || name == "tls-crypt" || name == "tls-auth") && len(args) > 0 {
			set[name] = []string{strings.Join(append([]string{name, "group-tls.key"}, quoted(args[1:])...), " ")}
		}
	})
	if !s.cfg.GroupCustom {
		set[poolFile] = nil
	}
	if p.Dev == "" || p.Dev == "tun" {
		set["dev"] = []string{"dev tun"}
	} else {
		set["dev"] = []string{"dev " + p.Dev, "dev-type tun"}
	}
	if p.Group != "" {
		set["user"], set["group"] = []string{"user nobody"}, []string{"group " + p.Group}
	}
	if len(st.Seed.DH) > 0 {
		set["dh"] = []string{"dh group-dh.pem"}
	}
	if st.Seed.OutsideCA {
		if err := outsideCA(st, set, allowed); err != nil {
			return "", err
		}
	}
	// Only for trapdoor's own two-factor check; a check of the admin's is a custom line.
	set["auth-user-pass-verify"] = []string{fmt.Sprintf(`auth-user-pass-verify "%s" via-file`, p.AuthVerify)}
	conf, err := serverconf.ForMember(st.Seed.ServerConf, from, to, set, allowed)
	if errors.Is(err, serverconf.ErrCustom) {
		return "", fmt.Errorf("%w. Put the files it needs on the node, then set TD_GROUP_CUSTOM_CONFIG=on for the node's agent", err)
	}
	return conf, err
}

// memberConf is memberLines with this server's port and subnet, when the node
// has everything it needs.
func (s *Server) memberConf(req api.GroupJoin, from, to netip.Prefix) (string, error) {
	conf, err := s.memberLines(req.State, from, to, s.cfg.GroupCustom)
	if err != nil {
		return "", err
	}
	if bad := serverconf.CheckCustom(conf, s.cfg.OpenVPNDir); len(bad) > 0 {
		return "", fmt.Errorf("the main server's own scripts and plugins do not work here: %s", strings.Join(bad, "; "))
	}
	if req.State.Seed.OutsideCA {
		if err := s.checkOutsideCA(conf, req.State.Seed); err != nil {
			return "", err
		}
	}
	sc := serverconf.ParseDefault(conf, req.State.Seed.Topology)
	sc.Port, sc.Proto, sc.Subnet = req.Port, req.Proto, to.String()
	return serverconf.Apply(conf, sc), nil
}

// handleGroupLeave takes a member back to "not set up": OpenVPN stops and the
// copy of the clients goes, so nobody revoked later can connect here.
func (s *Server) handleGroupLeave(w http.ResponseWriter, r *http.Request) {
	s.restartMu.Lock()
	defer s.restartMu.Unlock()
	if _, ok := s.member(); !ok {
		httpx.WriteError(w, http.StatusConflict, "this server is not a member of a group")
		return
	}
	s.filesMu.Lock()
	defer s.filesMu.Unlock()
	// The access rules need server.conf and the clients' addresses: what they
	// are without a policy is rendered now and applied once OpenVPN is down.
	s.fwMu.Lock()
	_, hadPolicy, _ := s.loadPolicy()
	none := firewall.Policy{Default: firewall.Allow}
	firewall.Normalize(&none)
	_, open, fwErr := s.firewallState(none)
	s.fwMu.Unlock()
	// Without server.conf the supervisor does not start OpenVPN again.
	if err := os.Remove(s.conf.Path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	sctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	if err := s.mgmt.Signal(sctx, "SIGTERM"); err != nil {
		s.log.Info("group: OpenVPN did not answer on management", "err", err)
	}
	cancel()
	s.fwMu.Lock()
	if hadPolicy && fwErr == nil && s.firewallMode() != FirewallOff {
		if _, _, err := s.firewallTarget().apply(r.Context(), open.Rules, false); err != nil {
			s.log.Warn("group: access rules not reset", "err", err)
		}
	}
	_ = os.Remove(s.fwPath("json"))
	s.shaper().remove(r.Context())
	s.fwMu.Unlock()
	s.setPKI(nil)
	pki.RemoveMember(s.cfg.PKIDir)
	if files, err := s.ccd.All(); err == nil {
		for name := range files {
			_ = s.ccd.Remove(name)
		}
	}
	for _, f := range []string{"group-server.key", "group-server.crt", "group-tls.key", "group-dh.pem", "trapdoor-group.json"} {
		_ = os.Remove(filepath.Join(s.cfg.OpenVPNDir, f))
	}
	s.files = clientFiles{}
	s.log.Info("group: left; this server is not set up any more")
	w.WriteHeader(http.StatusNoContent)
}
