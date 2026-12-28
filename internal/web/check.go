package web

import (
	"context"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/shuricksumy/trapdoor/internal/agent"
	"github.com/shuricksumy/trapdoor/internal/api"
	"github.com/shuricksumy/trapdoor/internal/connlog"
	"github.com/shuricksumy/trapdoor/internal/firewall"
	"github.com/shuricksumy/trapdoor/internal/httpx"
	"github.com/shuricksumy/trapdoor/internal/store"
)

// Check this client: why a device cannot connect or cannot reach an address,
// from what trapdoor knows (certificate, server, sessions, failed attempts,
// routes, access rules) plus a ping from the server.

// Step states.
const (
	stepOK   = "ok"
	stepWarn = "warn"
	stepBad  = "bad"
	stepInfo = "info"
)

// CheckStep is one thing checked.
type CheckStep struct {
	Title  string `json:"title"`
	Status string `json:"status"` // ok, warn, bad, info
	Text   string `json:"text"`
	// Fix opens the page where it is fixed.
	Fix *CheckFix `json:"fix,omitempty"`
}

// CheckFix links to a page of the UI.
type CheckFix struct {
	Label string `json:"label"`
	Path  string `json:"path"`
}

// ClientCheck is GET /api/v1/servers/{server}/check/{name}.
type ClientCheck struct {
	Name   string      `json:"name"`
	Target string      `json:"target,omitempty"`
	Status string      `json:"status"` // the worst step
	Answer string      `json:"answer"` // in one sentence
	Steps  []CheckStep `json:"steps"`
}

// refusedWords says what a refused attempt means, as on the Connected page.
var refusedWords = map[string]string{
	api.ConnLogin:    "wrong password or authenticator code. The certificate is right; check the client's two-factor login",
	api.ConnRevoked:  "the client is blocked (its certificate is revoked). Unblock it, or issue a new one and send the new profile",
	api.ConnExpired:  "the certificate has expired. Renew it and send the new profile",
	api.ConnCert:     "the certificate was not accepted, so the profile belongs to another server or an earlier certificate authority. Send a new profile",
	api.ConnTimeout:  "the connection did not finish: the answers did not get through to the device",
	api.ConnCipher:   "the device and the server have no data cipher in common. Update the app on the device, or add its cipher to data-ciphers in server.conf",
	api.ConnRejected: "the certificate is valid, but the server's own settings turned it away",
}

// rejectedWords: which setting turned a client away (ConnRejected's Detail).
var rejectedWords = map[string]string{
	api.RejectDisable:  "its client file (ccd) has disable",
	api.RejectConnect:  "the client-connect script or plugin refused it",
	api.RejectVerify:   "the tls-verify script or plugin refused its certificate",
	api.RejectEKU:      "the certificate does not have the extended key usage remote-cert-eku asks for",
	api.RejectKU:       "the certificate does not have the key usage remote-cert-ku asks for",
	api.RejectCertType: "it is not a client certificate (remote-cert-tls client)",
	api.RejectX509Name: "its certificate name does not match verify-x509-name",
	api.RejectOptions:  "its DCO or compression options are not allowed",
}

// troubleWindow: how far back the check looks for dropped connections and a
// shared profile.
const troubleWindow = 24 * time.Hour

func (s *Server) registerCheckRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/servers/{server}/check/{name}", s.handleCheck)
}

func (s *Server) handleCheck(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	c := checker{s: s, ctx: r.Context(), id: r.PathValue("server"), name: r.PathValue("name"), b: s.agent(r), now: s.Now()}
	if t := strings.TrimSpace(q.Get("target")); t != "" {
		ip, err := netip.ParseAddr(t)
		if err != nil || !ip.Is4() {
			httpx.WriteError(w, http.StatusBadRequest, "target: an IPv4 address, like 192.168.1.20")
			return
		}
		c.target = ip
	}
	if p := q.Get("port"); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 || n > 65535 {
			httpx.WriteError(w, http.StatusBadRequest, "port: 1 to 65535")
			return
		}
		if !c.target.IsValid() {
			httpx.WriteError(w, http.StatusBadRequest, "a port needs an address")
			return
		}
		c.port = n
	}
	info, err := c.b.ServerInfo(r.Context())
	if err != nil {
		s.agentError(w, err)
		return
	}
	c.info = info
	if c.target.IsValid() {
		s.audit(r, "client.check", c.name+" "+c.target.String())
	}
	out, err := c.run()
	if err != nil {
		s.agentError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

type checker struct {
	s      *Server
	ctx    context.Context
	id     string
	name   string
	b      AgentClient
	info   api.ServerInfo
	now    time.Time
	target netip.Addr
	port   int
	steps  []CheckStep
	online bool // the client is connected now
}

func (c *checker) add(title, status, text string, fix ...CheckFix) {
	st := CheckStep{Title: title, Status: status, Text: text}
	if len(fix) > 0 {
		st.Fix = &fix[0]
	}
	c.steps = append(c.steps, st)
}

func (c *checker) run() (ClientCheck, error) {
	out := ClientCheck{Name: c.name}
	var err error
	if c.info.Type == api.TypeOpenVPN {
		err = c.openvpn()
	} else {
		err = c.wireguard()
	}
	if err != nil {
		return out, err
	}
	if c.target.IsValid() {
		out.Target = c.target.String()
		if c.port > 0 {
			out.Target = netip.AddrPortFrom(c.target, uint16(c.port)).String()
		}
	}
	out.Steps = c.steps
	out.Status, out.Answer = stepOK, "Nothing wrong found: everything trapdoor can see is in order."
	if !c.target.IsValid() && !c.online {
		out.Status = stepWarn
	}
	for _, want := range []string{stepBad, stepWarn} {
		if i := slices.IndexFunc(c.steps, func(s CheckStep) bool { return s.Status == want }); i >= 0 {
			out.Status, out.Answer = want, c.steps[i].Text
			break
		}
	}
	return out, nil
}

// ago is "5 min ago" or "3 days ago", with the date beyond a day.
func (c *checker) ago(t time.Time) string {
	d := c.now.Sub(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%d min ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d h ago", int(d.Hours()))
	}
	return fmt.Sprintf("%d days ago (%s)", int(d.Hours()/24), t.In(c.s.Location).Format("Jan 2"))
}

func clientsPage(name string) CheckFix {
	return CheckFix{Label: "Open the client", Path: "/clients?q=" + url.QueryEscape(name)}
}

// server: is the server itself in a state to accept anybody?
func (c *checker) server() bool {
	switch {
	case c.info.Stopped:
		c.add("Server", stepBad, "The server is stopped, so nobody can connect. Start it on the Servers page.", CheckFix{"Servers", "/servers"})
	case c.info.MgmtError != "":
		c.add("Server", stepBad, "OpenVPN does not answer on its management interface: it may not be running. "+c.info.MgmtError, CheckFix{"Server", "/server"})
	case !c.info.CANotAfter.IsZero() && c.info.CANotAfter.Before(c.now):
		c.add("Server", stepBad, "The certificate authority expired "+c.ago(c.info.CANotAfter)+", so no client can connect.")
	default:
		for _, crl := range c.info.CRLs {
			if crl.Error == "" && !crl.NextUpdate.IsZero() && crl.NextUpdate.Before(c.now) {
				c.add("Server", stepBad, fmt.Sprintf("The revocation list %s expired %s: OpenVPN rejects every client until it is renewed.", crl.Path, c.ago(crl.NextUpdate)))
				return false
			}
		}
		what := "The server is running"
		if v := c.info.OpenVPNVersion; v != "" {
			what = strings.Join(strings.Fields(v)[:min(2, len(strings.Fields(v)))], " ") + " is running"
		}
		c.add("Server", stepOK, what+".")
		return true
	}
	return false
}

func (c *checker) openvpn() error {
	cert, err := c.b.GetCert(c.ctx, c.name)
	unknown := agent.IsStatus(err, http.StatusNotFound)
	if unknown {
		// Not issued by trapdoor (another CA, or the name comes from
		// x509-username-field), but it connects or tries to: check the rest.
		if !c.seen() {
			c.add("Client", stepBad, "There is no client "+c.name+" on this server.")
			return nil
		}
	} else if err != nil {
		return err
	}
	warn := time.Duration(c.s.ExpiryWarnDays) * 24 * time.Hour
	switch {
	case unknown:
		c.add("Client", stepInfo, "Its certificate was not issued by trapdoor (another certificate authority, or the name comes from x509-username-field), so it is not checked here. The rest is.")
	case cert.Status == "revoked":
		c.add("Client", stepBad, "It is blocked: its certificate was revoked "+c.ago(cert.RevokedAt)+". Unblock it, or issue a new client and send its profile.", clientsPage(c.name))
	case cert.Status == "expired" || cert.NotAfter.Before(c.now):
		c.add("Client", stepBad, "The certificate expired "+c.ago(cert.NotAfter)+", so it cannot connect. Renew it and send the new profile.", clientsPage(c.name))
	case cert.NotAfter.Before(c.now.Add(warn)):
		c.add("Client", stepWarn, "The certificate expires on "+cert.NotAfter.In(c.s.Location).Format("Jan 2, 2006")+". Renew it before then.", clientsPage(c.name))
	default:
		text := "The certificate is valid until " + cert.NotAfter.In(c.s.Location).Format("Jan 2, 2006") + "."
		if a, err := c.b.ClientAuth(c.ctx, c.name); err == nil {
			switch {
			case a.TOTP && a.Static:
				text += " It logs in with its static password followed by an authenticator code."
			case a.TOTP:
				text += " It logs in with an authenticator code."
			case a.Static:
				text += " It logs in with a static password."
			}
		}
		c.add("Client", stepOK, text)
	}
	if !c.server() {
		return nil
	}
	c.openvpnConnection()
	if c.target.IsValid() {
		return c.openvpnTarget()
	}
	return nil
}

// seen: the name has sessions, now or in the history, or attempts.
func (c *checker) seen() bool {
	if live, err := c.b.Sessions(c.ctx); err == nil && slices.ContainsFunc(live.Sessions, func(x api.Session) bool { return x.Name == c.name }) {
		return true
	}
	ok, _ := c.s.Stats.DB.KnownName(c.ctx, c.id, c.name)
	return ok
}

func (c *checker) openvpnConnection() {
	live, err := c.b.Sessions(c.ctx)
	if err != nil {
		c.add("Connection", stepWarn, "The live sessions cannot be read: "+err.Error())
		return
	}
	var mine []api.Session
	for _, x := range live.Sessions {
		if x.Name == c.name {
			mine = append(mine, x)
		}
	}
	db := c.s.Stats.DB
	loops, _ := db.ReconnectLoops(c.ctx, c.id, c.now.Add(-loopWindow))
	loop := slices.IndexFunc(loops, func(l store.ReconnectLoop) bool { return l.Name == c.name })
	switch {
	case len(mine) > 1:
		c.online = true
		c.add("Connection", stepWarn, fmt.Sprintf("Connected %d times at once (from %s). The same profile is used on several devices; give each its own client.", len(mine), addrs(mine)))
	case len(mine) == 1:
		c.online = true
		x := mine[0]
		if x.Emergency {
			c.add("Connection", stepWarn, fmt.Sprintf("Connected %s from %s through emergency access, at %s. Install a new profile on the device, then end emergency access.", c.ago(x.ConnectedSince), host(x.RealAddress), x.VirtualAddress), clientsPage(c.name))
			break
		}
		c.add("Connection", stepOK, fmt.Sprintf("Online: connected %s from %s, with the VPN address %s.", c.ago(x.ConnectedSince), host(x.RealAddress), x.VirtualAddress))
	}
	mineAll, _ := db.ClientAttempts(c.ctx, c.id, c.name, c.now.Add(-7*24*time.Hour))
	recent := func(kind string, since time.Duration) (n int, ips []string) {
		for _, a := range mineAll {
			if a.Kind == kind && c.now.Sub(a.Last) <= since {
				n += a.Count
				if !slices.Contains(ips, a.IP) {
					ips = append(ips, a.IP)
				}
			}
		}
		return n, ips
	}
	dup, dupIPs := recent(api.ConnDuplicate, troubleWindow)
	if loop >= 0 {
		l := loops[loop]
		why := "Usually its profile is used on two devices, which push each other out: give each device its own client."
		if dup > 0 {
			why = "Its profile is used on two devices, which push each other out: give each device its own client."
		}
		c.add("Reconnects", stepWarn, fmt.Sprintf("It connected %d times in the last 24 hours, from %s. %s", l.Count, strings.Join(l.IPs, ", "), why))
	} else if dup > 0 {
		c.add("Shared profile", stepWarn, fmt.Sprintf("A second device with this client's profile connected %s in the last 24 hours (from %s) and pushed the first one out. Give each device its own client.", times(dup), strings.Join(dupIPs, ", ")), clientsPage(c.name))
	}
	if lost, _ := recent(api.ConnLost, troubleWindow); lost > 0 {
		status, text := stepInfo, fmt.Sprintf("The server dropped it %s in the last 24 hours because the device stopped answering. That happens when a phone sleeps or changes networks.", times(lost))
		if lost >= 10 {
			status, text = stepWarn, fmt.Sprintf("The server dropped it %s in the last 24 hours because the device stopped answering: its network keeps breaking, or something on the way drops UDP after a while (try a lower keepalive, or TCP).", times(lost))
		}
		c.add("Dropped", status, text)
	}
	if n, _ := recent(api.ConnSource, 7*24*time.Hour); n > 0 {
		var from []string
		for _, a := range mineAll {
			if a.Kind == api.ConnSource && !slices.Contains(from, a.Detail) {
				from = append(from, a.Detail)
			}
		}
		c.add("Packets", stepWarn, "It sent packets from "+strings.Join(from, ", ")+", which is neither its VPN address nor a network behind it, and the server dropped them. If that network is behind this device, add it to the client's networks; otherwise the device sends other traffic into the VPN without NAT.", CheckFix{"Network page", "/network"})
	}
	if d, _ := db.LastDetail(c.ctx, c.id, c.name, api.ConnOK); d != "" {
		c.add("Device", stepInfo, "At its last connect it reported "+d+".")
	}
	if c.online {
		return
	}

	last, _ := db.LastDisconnect(c.ctx, c.id, c.name)
	var refused *store.AttemptRow
	if failed, err := db.FailedAttempts(c.ctx, c.id, c.now.Add(-7*24*time.Hour)); err == nil {
		for i, a := range failed {
			after := last
			if a.Kind == api.ConnCipher || a.Kind == api.ConnRejected {
				// OpenVPN keeps the refused client for a few seconds, which
				// ends as a short session after the attempt
				after = last.Add(-time.Minute)
			}
			if a.Name == c.name && refusedWords[a.Kind] != "" && a.Last.After(after) && (refused == nil || a.Last.After(refused.Last)) {
				refused = &failed[i]
			}
		}
	}
	c.s.attempts.mu.Lock()
	old := c.s.attempts.servers[c.id] != nil && c.s.attempts.servers[c.id].old
	c.s.attempts.mu.Unlock()
	switch {
	case refused != nil:
		why := refusedWords[refused.Kind]
		if refused.Kind == api.ConnLogin && refused.Detail == api.LoginMissing {
			why = "its profile sends no password, and the server asks for one. Send a new profile"
		}
		if why == "" {
			why = refused.Kind
		}
		if refused.Kind == api.ConnCert && refused.Detail == "CRL has expired" {
			why = "the revocation list has expired, so OpenVPN rejects every client"
		}
		if refused.Kind == api.ConnCipher && refused.Detail != "" {
			why += " (the device offers " + refused.Detail + ")"
		}
		if w := rejectedWords[refused.Detail]; refused.Kind == api.ConnRejected && w != "" {
			why += ": " + w
		}
		c.add("Connection", stepBad, fmt.Sprintf("Not connected. Its last attempt, %s from %s, was refused: %s.", c.ago(refused.Last), refused.IP, why), CheckFix{"Failed attempts", "/sessions"})
		if slices.Contains(refusedKinds, refused.Kind) && c.info.Emergency == nil {
			c.add("Out of reach?", stepInfo, "If nobody can get to the device to install a new profile, emergency access lets it in with the old one for a limited time: More → Emergency access on the Clients page.", clientsPage(c.name))
		}
	case !last.IsZero():
		text := "Not connected now. Last online " + c.ago(last) + "."
		if !old {
			text += " No attempt with this client's certificate reached the server since: the device has not tried, or its network or the server's address or port in its profile keeps it from getting here."
		}
		c.add("Connection", stepWarn, text)
	default:
		text := "It has never connected."
		if !old {
			text += " No attempt with this client's certificate reached the server in the last 7 days: the device is not trying, or the server's address, port or protocol in its profile is wrong, or its network blocks them."
			if n := c.unknownKinds(api.ConnKey); n > 0 {
				text += fmt.Sprintf(" %d attempts from unknown devices had a wrong TLS key in the last 24 hours: maybe an old profile.", n)
			}
			if n := c.unknownKinds(api.ConnTLS); n > 0 {
				text += fmt.Sprintf(" %d attempts from unknown devices failed in the TLS handshake in the last 24 hours: maybe an old app, or a profile with tls-cipher or tls-version settings the server does not have.", n)
			}
		}
		c.add("Connection", stepWarn, text)
	}
}

// unknownKinds counts attempts of a kind in the last day: they fail before
// the client's name is known.
func (c *checker) unknownKinds(kind string) int {
	failed, err := c.s.Stats.DB.FailedAttempts(c.ctx, c.id, c.now.Add(-24*time.Hour))
	n := 0
	for _, a := range failed {
		if err == nil && a.Kind == kind {
			n += a.Count
		}
	}
	return n
}

// times: "once", "3 times".
func times(n int) string {
	if n == 1 {
		return "once"
	}
	return strconv.Itoa(n) + " times"
}

func (c *checker) openvpnTarget() error {
	sn, err := c.b.ServerNetwork(c.ctx)
	if err != nil {
		return err
	}
	cn, err := c.b.ClientNetwork(c.ctx, c.name)
	if err != nil && !agent.IsStatus(err, http.StatusNotFound) {
		return err
	}
	var set api.ServerSettings
	if sc, err := c.b.ServerConfig(c.ctx); err == nil {
		set = sc.Settings
	}
	named := map[string]api.NamedNetwork{}
	if nn, err := c.b.NamedNetworks(c.ctx); err == nil {
		for _, n := range nn.Networks {
			named[n.Name] = n
		}
	}
	t, subnet := c.target, prefix(sn.Subnet)

	// 1. Does the client send it into the VPN?
	if in(t, sn.ClientLANs[c.name]) {
		c.add("On the device", stepInfo, t.String()+" is in the network behind this client itself, so its traffic does not go through the VPN.")
		return nil
	}
	via := ""
	switch {
	case subnet.IsValid() && subnet.Contains(t):
		via = "it is in the VPN network"
	case cn.FullTunnel || sn.PushesFullTunnel || set.FullTunnel:
		via = "all of the client's traffic goes through the VPN"
	case in(t, cn.Routes):
		via = "the client gets a route to it (its own network settings)"
	case in(t, set.PushRoutes):
		via = "every client gets a route to it (server settings)"
	default:
		for _, u := range cn.Named {
			if n, ok := named[u.Name]; ok && u.As == api.NamedRoute && in(t, n.Networks) {
				via = "the client gets a route to it (named network " + n.Name + ")"
			}
		}
	}
	if via == "" {
		c.add("On the device", stepBad, "The client does not send "+t.String()+" through the VPN: it gets no route to it. Add the network to the client's routes; it applies when the client reconnects.",
			CheckFix{"Network settings", "/network?tab=clients"})
		return nil
	}
	c.add("On the device", stepOK, "The client sends it through the VPN: "+via+".")

	// 2. Where does the server send it?
	gw, offline := c.openvpnGateway(sn, set)
	if offline {
		return nil
	}

	// 3. Access rules, then 4. an answer.
	c.access(sn.StaticIPs[c.name] != "", gw != "" && set.ClientToClient)
	c.reach()
	return nil
}

// openvpnGateway checks the way from the server to the target; offline: it
// lies behind a client that is not connected.
func (c *checker) openvpnGateway(sn api.ServerNetwork, set api.ServerSettings) (gw string, offline bool) {
	t := c.target
	live, _ := c.b.Sessions(c.ctx)
	connected := func(name string) (string, bool) {
		for _, x := range live.Sessions {
			if x.Name == name {
				return x.VirtualAddress, true
			}
		}
		return "", false
	}
	if sn.ServerIP != "" && t.String() == sn.ServerIP {
		c.add("On the server", stepOK, "It is the VPN server's own address.")
		return "", false
	}
	if p := prefix(sn.Subnet); p.IsValid() && p.Contains(t) {
		owner := ""
		for _, x := range live.Sessions {
			if x.VirtualAddress == t.String() {
				owner = x.Name
			}
		}
		for n, ip := range sn.StaticIPs {
			if owner == "" && ip == t.String() {
				owner = n
			}
		}
		switch owner {
		case "":
			c.add("On the server", stepBad, "No client has the VPN address "+t.String()+" now.")
			return "", true
		case c.name:
			c.add("On the server", stepInfo, "It is this client's own VPN address.")
			return "", true
		}
		if _, ok := connected(owner); !ok {
			c.add("On the server", stepBad, "It is the VPN address of "+owner+", which is not connected now.", clientsPage(owner))
			return owner, true
		}
		c.add("On the server", stepOK, "It is the VPN address of "+owner+", which is connected.")
		return owner, false
	}
	for n, lans := range sn.ClientLANs {
		if !in(t, lans) {
			continue
		}
		// with DCO OpenVPN adds the kernel route for each iroute itself
		if !sn.DCO && !in(t, sn.Routes) {
			c.add("On the server", stepBad, "It is behind client "+n+", but the server has no route to that network, so it never sends it there.", CheckFix{"Network page", "/network"})
			return n, true
		}
		addr, ok := connected(n)
		if !ok {
			c.add("On the server", stepBad, "It is behind client "+n+", which is not connected now, so nothing gets there.", clientsPage(n))
			return n, true
		}
		how := ""
		if sn.DCO && !in(t, sn.Routes) {
			how = " OpenVPN (DCO) routes that network to it."
		}
		c.add("On the server", stepOK, "It is behind client "+n+", which is connected (VPN address "+addr+")."+how+" That device must also forward the traffic and send the answers back through the VPN.")
		return n, false
	}
	c.add("On the server", stepInfo, "It is reached through the server's own network: a network the server is in, or the internet.")
	return "", false
}

// access applies the access rules; bypass: client-to-client traffic that
// OpenVPN passes itself.
func (c *checker) access(hasIP, bypass bool) {
	fw, err := c.b.Firewall(c.ctx)
	if err != nil {
		c.add("Access rules", stepWarn, "The access rules cannot be read: "+err.Error())
		return
	}
	switch {
	case fw.Mode == "off":
		c.add("Access rules", stepInfo, "Access rules are turned off on this node (TD_FIREWALL=off).")
		return
	case bypass:
		c.add("Access rules", stepInfo, "server.conf has client-to-client: OpenVPN passes traffic between clients itself, so the access rules do not apply.")
		return
	case !fw.Policy.Enabled:
		c.add("Access rules", stepOK, "Access rules are off: everything is allowed.")
		return
	}
	d := firewall.Decide(fw.Policy, c.name, hasIP, c.target, c.port)
	text := "Allowed by default."
	status := stepOK
	if d.Rule > 0 {
		r := fw.Policy.Rules[d.Rule-1]
		text = fmt.Sprintf("Allowed by rule %d", d.Rule)
		if !d.Allowed {
			text = fmt.Sprintf("Blocked by rule %d", d.Rule)
		}
		if r.Note != "" {
			text += " (" + r.Note + ")"
		}
		text += "."
	} else if !d.Allowed {
		text = "Blocked: no rule allows it, and everything else is blocked."
	}
	if !d.Allowed {
		status = stepBad
	}
	if len(d.Some) > 0 {
		text += fmt.Sprintf(" Rules %s before it decide only some protocols or ports.", nums(d.Some))
		if status == stepOK {
			status = stepWarn
		}
	}
	if len(d.Inactive) > 0 {
		text += fmt.Sprintf(" Rules %s for this client do nothing: it has no fixed VPN address.", nums(d.Inactive))
		if status == stepOK {
			status = stepWarn
		}
	}
	if !fw.Applied && fw.Mode != "off" {
		text += " The latest rules are not applied yet."
		if status == stepOK {
			status = stepWarn
		}
	}
	c.add("Access rules", status, text, CheckFix{"Access rules", "/access"})
}

// reach pings the target (or tries its port) from the server.
func (c *checker) reach() {
	req, tool := api.ToolRequest{Target: c.target.String(), Count: 3}, "ping"
	if c.port > 0 {
		req, tool = api.ToolRequest{Target: c.target.String(), Ports: strconv.Itoa(c.port)}, "tcp"
	}
	res, err := c.b.RunTool(c.ctx, tool, req)
	switch {
	case agent.IsStatus(err, http.StatusConflict):
		c.add("Answer", stepInfo, "Not tried: another tool is running on this node. Check again in a moment.")
	case err != nil:
		c.add("Answer", stepInfo, "Not tried: "+err.Error())
	case res.OK:
		c.add("Answer", stepOK, "The server gets an answer: "+res.Summary+".")
	case tool == "tcp":
		c.add("Answer", stepBad, "The server cannot open port "+strconv.Itoa(c.port)+": "+res.Summary+". The device is off, the service is not running, or a firewall on the way blocks it.")
	default:
		c.add("Answer", stepWarn, "The server gets no answer to ping ("+res.Summary+"). The device may be off or not answer ping; try with its port.")
	}
}

func (c *checker) wireguard() error {
	p, err := c.b.Peer(c.ctx, c.name)
	if agent.IsStatus(err, http.StatusNotFound) {
		c.add("Client", stepBad, "There is no client "+c.name+" on this server.")
		return nil
	}
	if err != nil {
		return err
	}
	switch {
	case p.Disabled:
		c.add("Client", stepBad, "The client is turned off, so it is not in the server's config. Turn it on on the Clients page.", clientsPage(c.name))
		return nil
	case p.Expired:
		c.add("Client", stepBad, "Its end date has passed, so it is not in the server's config. Change the end date on the Clients page.", clientsPage(c.name))
		return nil
	}
	c.add("Client", stepOK, "The client is on, with the VPN address "+p.Address+".")
	if c.info.Stopped {
		c.add("Server", stepBad, "The server is stopped, so nobody can connect. Start it on the Servers page.", CheckFix{"Servers", "/servers"})
		return nil
	}
	c.add("Server", stepOK, "The server is running.")
	switch {
	case p.Connected:
		c.online = true
		c.add("Connection", stepOK, "Connected: last handshake "+c.ago(p.LastHandshake)+" from "+host(p.Endpoint)+".")
	case !p.LastHandshake.IsZero():
		c.add("Connection", stepWarn, "Not connected now. Last handshake "+c.ago(p.LastHandshake)+" from "+host(p.Endpoint)+".")
	default:
		c.add("Connection", stepWarn, "No handshake yet. WireGuard does not answer a device with a wrong key, so nothing shows up when it tries: check that the device uses this client's current config, that the server's address and port in it are right, and that UDP gets through its network.")
	}
	if !c.target.IsValid() {
		return nil
	}
	t := c.target
	if strings.TrimSuffix(p.Address, "/32") == t.String() {
		// the server reaches the client itself through the tunnel; the
		// access rules filter traffic from clients, not this
		c.add("On the server", stepInfo, "It is this client's own VPN address: the server reaches it through the tunnel, so an answer means the tunnel works both ways.")
		c.reach()
		return nil
	}
	if in(t, p.LAN) {
		c.add("On the device", stepInfo, t.String()+" is in the network behind this client itself, so its traffic does not go through the VPN.")
		return nil
	}
	allowed := p.AllowedIPs
	if len(allowed) == 0 {
		if set, err := c.b.WGSettings(c.ctx); err == nil {
			allowed = set.AllowedIPs
		}
	}
	if !in(t, allowed) {
		c.add("On the device", stepBad, "The client's config does not send "+t.String()+" through the VPN: it is not in its allowed IPs ("+strings.Join(allowed, ", ")+"). Add the network to the client, then load the new config on the device.", clientsPage(c.name))
		return nil
	}
	c.add("On the device", stepOK, "The client's config sends it through the VPN (allowed IPs "+strings.Join(allowed, ", ")+").")
	peers, err := c.b.Peers(c.ctx)
	if err != nil {
		return err
	}
	gw := ""
	for _, o := range peers {
		if o.Name == c.name {
			continue
		}
		if o.Address == t.String() || in(t, o.LAN) {
			gw = o.Name
			what := "It is behind client " + o.Name
			if o.Address == t.String() {
				what = "It is the VPN address of " + o.Name
			}
			if !o.Connected || o.Disabled || o.Expired {
				c.add("On the server", stepBad, what+", which is not connected now, so nothing gets there.", clientsPage(o.Name))
				return nil
			}
			c.add("On the server", stepOK, what+", which is connected.")
			break
		}
	}
	if gw == "" {
		c.add("On the server", stepInfo, "It is reached through the server's own network: a network the server is in, or the internet.")
	}
	c.access(true, false)
	c.reach()
	return nil
}

func prefix(s string) netip.Prefix {
	p, err := netip.ParsePrefix(s)
	if err != nil {
		if a, err := netip.ParseAddr(s); err == nil {
			return netip.PrefixFrom(a, a.BitLen())
		}
	}
	return p
}

// in: ip is in one of the networks.
func in(ip netip.Addr, nets []string) bool {
	for _, n := range nets {
		if p := prefix(n); p.IsValid() && p.Contains(ip) {
			return true
		}
	}
	return false
}

// host is the address without its port, also of OpenVPN 2.7's
// "udp4:203.0.113.5:4711" and "tcp4-server:203.0.113.5:4711".
func host(addr string) string {
	if ap, err := netip.ParseAddrPort(connlog.Address(addr)); err == nil {
		return ap.Addr().Unmap().String()
	}
	return addr
}

func addrs(list []api.Session) string {
	var out []string
	for _, x := range list {
		out = append(out, host(x.RealAddress))
	}
	return strings.Join(out, ", ")
}

func nums(n []int) string {
	var out []string
	for _, x := range n {
		out = append(out, strconv.Itoa(x))
	}
	return strings.Join(out, ", ")
}
