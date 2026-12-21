// Package connlog finds connection attempts in OpenVPN's log: clients that
// connected, and those that were turned away and why. The lines come from the
// management interface's log history ("log all"), so it needs no change to
// server.conf and no access to the container's log.
package connlog

import (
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
	reCN          = regexp.MustCompile(`(?:^|[,/]\s*)CN=([^,/]*)`)
	// lines about a packet that has no client yet end with its address
	reFrom = regexp.MustCompile(` from \[AF_INET6?\](\S+)$`)
)

// Parse returns the attempts in the log, oldest first. A line belongs to an
// attempt only by its start, never by text further in, since parts of some
// lines (names, peer info) come from the other side.
func Parse(lines []mgmt.LogLine) []api.ConnEvent {
	type attempt struct {
		name   string
		failed int // index in out + 1 of its failed login
	}
	open := map[string]*attempt{} // by address and port
	var out []api.ConnEvent
	for _, l := range lines {
		name, addr, msg := split(l.Text)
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
		case strings.HasPrefix(msg, "TLS Auth Error: Auth Username/Password verification failed"):
			add(api.ConnLogin, a.name, "")
			a.failed = len(out)
		case strings.HasPrefix(msg, "TLS Error: TLS key negotiation failed to occur within"):
			add(api.ConnTimeout, a.name, "")
		case strings.HasPrefix(msg, "WARNING: Bad encapsulated packet length from peer"):
			add(api.ConnJunk, "", "")
		case wrongKey(msg) && reFrom.MatchString(msg):
			add(api.ConnKey, "", "")
		default:
			if m := reVerifyOK.FindStringSubmatch(msg); m != nil {
				named(commonName(m[1]))
			} else if m := reAuthFailed.FindStringSubmatch(msg); m != nil {
				named(m[1])
			} else if m := reVerifyError.FindStringSubmatch(msg); m != nil {
				kind := api.ConnCert
				switch m[2] {
				case "certificate revoked":
					kind = api.ConnRevoked
				case "certificate has expired":
					kind = api.ConnExpired
				}
				cn := ""
				if m[1] == "0" { // otherwise it is a CA's name
					cn = clean(commonName(m[3]))
				}
				add(kind, cn, clean(m[2]))
			} else if m := reInitiated.FindStringSubmatch(msg); m != nil {
				named(m[1])
				if a.failed == 0 { // OpenVPN logs it for a refused login too
					add(api.ConnOK, a.name, "")
				}
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Time.Before(out[j].Time) })
	return out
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
