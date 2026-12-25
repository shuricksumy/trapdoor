// Package connlog finds connection attempts in OpenVPN's log: clients that
// connected, and those that were turned away and why. The lines come from the
// management interface's log history ("log all"), so it needs no change to
// server.conf and no access to the container's log.
package connlog

import (
	"math/big"
	"net/netip"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/shuricksumy/trapdoor/internal/api"
	"github.com/shuricksumy/trapdoor/internal/mgmt"
)

const maxName = 64

var (
	// "[alice] Peer Connection Initiated with [AF_INET]203.0.113.5:4711"
	reInitiated = regexp.MustCompile(`^\[(.*)\] Peer Connection Initiated with `)
	// "SENT CONTROL [alice]: 'AUTH_FAILED' (status=1)"
	reAuthFailed = regexp.MustCompile(`^SENT CONTROL \[(.*)\]: 'AUTH_FAILED`)
	// "VERIFY OK: depth=0, CN=alice"
	reVerifyOK = regexp.MustCompile(`^VERIFY OK: depth=0, (.*)$`)
	// "VERIFY ERROR: depth=0, error=certificate has expired: CN=alice, serial=12"
	reVerifyError = regexp.MustCompile(`^VERIFY ERROR: depth=(\d+), error=([^:]+): (.*)$`)
	reSerial      = regexp.MustCompile(`, serial=(\d{1,60})$`)
	reCN          = regexp.MustCompile(`(?:^|[,/]\s*)CN=([^,/]*)`)
	// lines about a packet that has no client yet end with its address
	reFrom = regexp.MustCompile(` from \[AF_INET6?\](\S+)$`)
	// "MULTI: new connection by client 'alice' will cause previous active sessions by this client to be dropped. ..."
	reDuplicate = regexp.MustCompile(`^MULTI: new connection by client '(.*)' will cause previous active sessions`)
	// "PUSH: No common cipher between server and client. Server data-ciphers: '…', client supported ciphers 'AES-128-CBC'"
	// ("client supports cipher '…'" from a client that sends no IV_CIPHERS)
	reNoCipher = regexp.MustCompile(`^PUSH: No common cipher between server and client\..*client (?:supported ciphers|supports cipher) '([^']*)'`)
	// "OpenSSL: error:0A0000C1:SSL routines::no shared cipher:"
	reOpenSSL = regexp.MustCompile(`^OpenSSL: error:[0-9A-Fa-f]+:[^:]*:[^:]*:([^:]+)`)
	// "[bob] Inactivity timeout (--ping-restart), restarting"
	reLost = regexp.MustCompile(`^\[(.*)\] Inactivity timeout \(--ping-restart\)`)
	// "MULTI: bad source address from client [192.168.77.5], packet dropped"
	reSource = regexp.MustCompile(`^MULTI: bad source address from client \[([0-9a-fA-F.:]+)\]`)
	// "peer info: IV_VER=2.7.10"
	rePeerInfo = regexp.MustCompile(`^peer info: (IV_VER|IV_PLAT|IV_GUI_VER)=(.*)$`)
	// "VERIFY SCRIPT ERROR: depth=0, CN=alice" (also PLUGIN)
	reVerifyScript = regexp.MustCompile(`^VERIFY (?:SCRIPT|PLUGIN) ERROR: depth=(\d+), (.*)$`)
)

// rejectedBy: lines with which the server's own rules turn a client away,
// before or after "Peer Connection Initiated" (see OpenVPN's ssl_verify.c and
// multi.c).
var rejectedBy = []struct{ prefix, detail string }{
	{"MULTI: client has been rejected due to 'disable' directive", api.RejectDisable},
	{"MULTI: client has been rejected due to incompatible DCO options", api.RejectOptions},
	{"MULTI: client has been rejected due to invalid compression options", api.RejectOptions},
	{"WARNING: Failed running command (--client-connect)", api.RejectConnect},
	{"WARNING: client-connect plugin call failed", api.RejectConnect},
	{"WARNING: client-connect-v2 plugin call failed", api.RejectConnect},
	{"MULTI: deferred --client-connect script returned CC_RET_FAILED", api.RejectConnect},
	{"VERIFY EKU ERROR", api.RejectEKU},
	{"VERIFY KU ERROR", api.RejectKU},
	{"VERIFY nsCertType ERROR", api.RejectCertType},
	{"VERIFY X509NAME ERROR", api.RejectX509Name},
}

// Parse returns the attempts in the log, oldest first. A line belongs to an
// attempt only by its start, never by text further in, since parts of some
// lines (names, peer info) come from the other side.
func Parse(lines []mgmt.LogLine) []api.ConnEvent {
	type attempt struct {
		name    string
		failed  int // index in out + 1 of its failed login
		ok      int // index in out + 1 of its connect
		verify  bool
		openssl string // OpenSSL's last reason
		reject  string // why the server's rules turned it away (rejectedBy)
		ver     string // peer info
		plat    string
		gui     string
	}
	open := map[string]*attempt{} // by address and port
	var out []api.ConnEvent
	last := "" // the address of the last line that had one
	for _, l := range lines {
		name, addr, msg := split(l.Text)
		// A few lines about the client being set up may carry no address;
		// they follow its "Peer Connection Initiated" line.
		at := addr
		if at == "" {
			at = last
		}
		if a := open[at]; a != nil {
			if m := reDuplicate.FindStringSubmatch(msg); m != nil && addr == "" {
				out = append(out, api.ConnEvent{Time: l.Time, Kind: api.ConnDuplicate, Name: clean(m[1]), Address: at})
				continue
			}
			if m := reNoCipher.FindStringSubmatch(msg); m != nil {
				detail := clean(m[1])
				if a.ok > 0 { // it was counted as connected a moment ago
					out[a.ok-1].Kind, out[a.ok-1].Detail = api.ConnCipher, detail
					a.ok = 0
				} else {
					out = append(out, api.ConnEvent{Time: l.Time, Kind: api.ConnCipher, Name: a.name, Address: at, Detail: detail})
				}
				continue
			}
		}
		if addr == "" {
			m := reFrom.FindStringSubmatch(msg)
			if m == nil || !wrongKey(msg) {
				continue
			}
			if a := address(m[1]); a != "" {
				out = append(out, api.ConnEvent{Time: l.Time, Kind: api.ConnKey, Address: a})
			}
			continue
		}
		a := open[addr]
		if a == nil {
			a = &attempt{}
			open[addr] = a
		}
		if name != "" {
			a.name = name
		}
		last = addr
		add := func(kind, name, detail string) {
			out = append(out, api.ConnEvent{Time: l.Time, Kind: kind, Name: name, Address: addr, Detail: detail})
		}
		named := func(n string) {
			if n = clean(n); n == "" || n == "UNDEF" {
				return
			}
			a.name = n
			if a.failed > 0 {
				out[a.failed-1].Name = n
			}
		}
		switch {
		case strings.HasPrefix(msg, "TLS: Initial packet from "), strings.HasPrefix(msg, "SIGTERM["), strings.HasPrefix(msg, "SIGUSR1["):
			delete(open, addr) // the port may be used again
		case strings.HasPrefix(msg, "TLS Error: TLS handshake failed"):
			// after a refused certificate it only repeats that
			if !a.verify && a.openssl != "" {
				add(api.ConnTLS, a.name, a.openssl)
			}
		case strings.HasPrefix(msg, "TLS Auth Error: Auth Username/Password verification failed"):
			add(api.ConnLogin, a.name, "")
			a.failed = len(out)
		case strings.HasPrefix(msg, "TLS Error: Auth Username/Password was not provided by peer"):
			// a profile without auth-user-pass, from before the server asked for a login
			add(api.ConnLogin, a.name, api.LoginMissing)
			a.failed = len(out)
			a.verify = true // "TLS handshake failed" follows
		case strings.HasPrefix(msg, "TLS Error: TLS key negotiation failed to occur within"):
			add(api.ConnTimeout, a.name, "")
		case strings.HasPrefix(msg, "WARNING: Bad encapsulated packet length from peer"):
			add(api.ConnJunk, "", "")
		case wrongKey(msg) && reFrom.MatchString(msg):
			add(api.ConnKey, "", "")
		case rejection(msg) != "":
			a.reject = rejection(msg)
			switch {
			case strings.HasPrefix(msg, "VERIFY "): // the TLS handshake ends here
				a.verify = true
				add(api.ConnRejected, a.name, a.reject)
			case a.ok > 0: // counted as connected a moment ago
				out[a.ok-1].Kind, out[a.ok-1].Detail = api.ConnRejected, a.reject
				a.ok = 0
			}
		default:
			if m := rePeerInfo.FindStringSubmatch(msg); m != nil {
				v := peerValue(m[2])
				switch m[1] {
				case "IV_VER":
					a.ver = v
				case "IV_PLAT":
					a.plat = v
				case "IV_GUI_VER":
					a.gui = strings.ReplaceAll(v, "_", " ")
				}
			} else if m := reOpenSSL.FindStringSubmatch(msg); m != nil {
				a.openssl = clean(m[1])
			} else if m := reLost.FindStringSubmatch(msg); m != nil {
				named(m[1])
				add(api.ConnLost, a.name, "")
			} else if m := reSource.FindStringSubmatch(msg); m != nil {
				if ip, err := netip.ParseAddr(m[1]); err == nil {
					add(api.ConnSource, a.name, ip.String())
				}
			} else if m := reVerifyOK.FindStringSubmatch(msg); m != nil {
				named(commonName(m[1]))
			} else if m := reAuthFailed.FindStringSubmatch(msg); m != nil {
				named(m[1])
				if a.ok > 0 { // after the handshake: a client-connect script, "disable", …
					out[a.ok-1].Kind, out[a.ok-1].Name, out[a.ok-1].Detail = api.ConnRejected, a.name, a.reject
					a.ok = 0
				}
			} else if m := reVerifyScript.FindStringSubmatch(msg); m != nil {
				a.verify = true
				cn := a.name
				if m[1] == "0" {
					cn = clean(commonName(m[2]))
				}
				add(api.ConnRejected, cn, api.RejectVerify)
			} else if m := reVerifyError.FindStringSubmatch(msg); m != nil {
				kind := api.ConnCert
				switch m[2] {
				case "certificate revoked":
					kind = api.ConnRevoked
				case "certificate has expired":
					kind = api.ConnExpired
				}
				a.verify = true
				cn := ""
				if m[1] == "0" { // otherwise it is a CA's name
					cn = clean(commonName(m[3]))
				}
				add(kind, cn, clean(m[2]))
				if m[1] == "0" && kind != api.ConnCert {
					out[len(out)-1].Serial = serial(m[3])
				}
			} else if m := reInitiated.FindStringSubmatch(msg); m != nil {
				named(m[1])
				if a.failed == 0 { // OpenVPN logs it for a refused login too
					add(api.ConnOK, a.name, device(a.ver, a.plat, a.gui))
					a.ok = len(out)
				}
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Time.Before(out[j].Time) })
	return out
}

// serial is the number after ", serial=" (decimal there) in hex, as in
// index.txt.
func serial(s string) string {
	m := reSerial.FindStringSubmatch(s)
	if m == nil {
		return ""
	}
	n, ok := new(big.Int).SetString(m[1], 10)
	if !ok {
		return ""
	}
	h := strings.ToUpper(n.Text(16))
	if len(h)%2 == 1 {
		h = "0" + h
	}
	return h
}

func rejection(msg string) string {
	for _, r := range rejectedBy {
		if strings.HasPrefix(msg, r.prefix) {
			return r.detail
		}
	}
	return ""
}

// device describes the client as it reports itself: "OpenVPN 2.6.12 on ios,
// OpenVPN Connect 3.4". The values come from the device: kept short and plain.
func device(ver, plat, gui string) string {
	if ver == "" && plat == "" && gui == "" {
		return ""
	}
	s := "OpenVPN"
	if ver != "" {
		s += " " + ver
	}
	if plat != "" {
		s += " on " + plat
	}
	if gui != "" {
		s += ", " + gui
	}
	return s
}

// peerValue keeps letters, digits and a few separators, at most 40 of them.
func peerValue(v string) string {
	v = strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', strings.ContainsRune("._-+ ", r):
			return r
		}
		return -1
	}, v)
	if len(v) > 40 {
		v = v[:40]
	}
	return strings.TrimSpace(v)
}

// wrongKey: the packet does not fit the tls-crypt / tls-auth key.
func wrongKey(msg string) bool {
	for _, p := range []string{
		"TLS Error: tls-crypt unwrapping failed from ",
		"TLS Error: can not extract tls-crypt-v2 client key from ",
		"TLS Error: could not determine wrapping from ",
		"TLS Error: incoming packet authentication failed from ",
		"TLS Error: cannot locate HMAC in incoming packet from ",
	} {
		if strings.HasPrefix(msg, p) {
			return true
		}
	}
	return false
}

// split takes "alice/udp4:203.0.113.5:4711 message" apart. OpenVPN before 2.7
// writes no protocol, and a client that has no name yet has only an address.
func split(s string) (name, addr, msg string) {
	head, rest, ok := strings.Cut(s, " ")
	if !ok {
		return "", "", s
	}
	if n, a, ok := strings.Cut(head, "/"); ok {
		name, head = n, a
	}
	if addr = address(head); addr == "" {
		return "", "", s
	}
	return clean(name), addr, rest
}

// address normalizes "udp4:203.0.113.5:4711", "203.0.113.5:4711" and
// "2001:db8::5:4711" (no brackets) to host:port; "" if it is none.
func address(s string) string {
	if i := strings.IndexByte(s, ':'); i > 0 && (strings.HasPrefix(s, "udp") || strings.HasPrefix(s, "tcp")) {
		s = s[i+1:]
	}
	i := strings.LastIndexByte(s, ':')
	if i < 0 {
		return ""
	}
	ip, err := netip.ParseAddr(strings.Trim(s[:i], "[]"))
	if err != nil {
		return ""
	}
	port, err := strconv.ParseUint(s[i+1:], 10, 16)
	if err != nil {
		return ""
	}
	return netip.AddrPortFrom(ip.Unmap().WithZone(""), uint16(port)).String()
}

func commonName(subject string) string {
	if m := reCN.FindStringSubmatch(subject); m != nil {
		return m[1]
	}
	return ""
}

// clean keeps a name printable and short: before the certificate is checked
// anybody can send one.
func clean(s string) string {
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f {
			return -1
		}
		return r
	}, s))
	if r := []rune(s); len(r) > maxName {
		s = string(r[:maxName])
	}
	return s
}

// Settled returns the events that are complete: the lines that name the
// client may come a moment after the event itself.
func Settled(ev []api.ConnEvent, now time.Time) []api.ConnEvent {
	out := make([]api.ConnEvent, 0, len(ev))
	for _, e := range ev {
		if !e.Time.After(now.Add(-2 * time.Second)) {
			out = append(out, e)
		}
	}
	return out
}
