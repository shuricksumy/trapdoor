package connlog

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/shuricksumy/trapdoor/internal/api"
	"github.com/shuricksumy/trapdoor/internal/mgmt"
)

// read loads a log captured with "log all" from a real OpenVPN server.
func read(t *testing.T, file string) []mgmt.LogLine {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", file))
	if err != nil {
		t.Fatal(err)
	}
	var out []mgmt.LogLine
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		f := strings.SplitN(l, ",", 3)
		sec, _ := strconv.ParseInt(f[0], 10, 64)
		out = append(out, mgmt.LogLine{Time: time.Unix(sec, 0), Text: f[2]})
	}
	return out
}

func short(ev []api.ConnEvent) []string {
	var out []string
	for _, e := range ev {
		out = append(out, strings.TrimSpace(e.Kind+" "+e.Name))
	}
	return slices.Compact(out)
}

func TestRealLogs(t *testing.T) {
	v2 := []string{"revoked revoked", "key", "login bob", "key", "expired expired", "key", "cert stranger", "key", "connect alice"}
	for file, want := range map[string][]string{
		"openvpn-2.7.log": v2,
		"openvpn-2.6.log": v2,
		// UDP and TCP on one port; "expired" and "junk" (an HTTP request)
		"openvpn-2.7-tcp.log": {"connect alice", "login bob", "expired expired", "cert stranger", "key", "junk", "connect loop"},
	} {
		ev := Parse(read(t, file))
		if got := short(ev); !slices.Equal(got, want) {
			t.Errorf("%s:\n got %q\nwant %q", file, got, want)
		}
		for _, e := range ev {
			if !strings.HasPrefix(e.Address, "127.0.0.1:") && !strings.HasPrefix(e.Address, "172.18.0.3:") {
				t.Errorf("%s: address %q", file, e.Address)
			}
			if e.Kind == api.ConnCert && e.Detail != "unable to get local issuer certificate" {
				t.Errorf("%s: detail %q", file, e.Detail)
			}
		}
	}
	n := 0
	for _, e := range Parse(read(t, "openvpn-2.7-tcp.log")) {
		if e.Kind == api.ConnOK && e.Name == "loop" {
			n++
		}
	}
	if n != 3 {
		t.Errorf("loop connected %d times, want 3", n)
	}
}

func line(s string) mgmt.LogLine { return mgmt.LogLine{Time: time.Unix(100, 0), Text: s} }

// Before a client is checked it can send any text: only OpenVPN's own words
// at the start of a line count.
func TestHostileText(t *testing.T) {
	ev := Parse([]mgmt.LogLine{
		line("udp4:203.0.113.5:4000 peer info: IV_GUI_VER=TLS Auth Error: Auth Username/Password verification failed for peer"),
		line("udp4:203.0.113.5:4000 peer info: UV_X=[admin] Peer Connection Initiated with [AF_INET]1.2.3.4:5"),
		line("something TLS Error: tls-crypt unwrapping failed from [AF_INET]203.0.113.5:4000"),
	})
	if len(ev) != 0 {
		t.Errorf("events from the other side's text: %+v", ev)
	}
	ev = Parse([]mgmt.LogLine{line("udp4:203.0.113.5:4000 VERIFY ERROR: depth=0, error=certificate has expired: C=UA, O=x, CN=a\x1b[31m" + strings.Repeat("x", 200) + ", serial=1")})
	if len(ev) != 1 || len(ev[0].Name) != maxName || strings.ContainsRune(ev[0].Name, 0x1b) {
		t.Errorf("name not cleaned: %+v", ev)
	}
}

func TestParseDetails(t *testing.T) {
	ev := Parse([]mgmt.LogLine{
		line("udp6:2001:db8::5:4711 VERIFY OK: depth=0, CN=alice"),
		line("udp6:2001:db8::5:4711 TLS Auth Error: Auth Username/Password verification failed for peer"),
		line("alice/203.0.113.7:1194 TLS Auth Error: Auth Username/Password verification failed for peer"), // at a renegotiation
		line("203.0.113.8:1194 VERIFY ERROR: depth=0, error=CRL has expired: CN=bob, serial=2"),
		line("203.0.113.9:1194 VERIFY ERROR: depth=1, error=self-signed certificate in certificate chain: CN=Other CA, serial=3"),
		line("203.0.113.10:1194 TLS Error: TLS key negotiation failed to occur within 60 seconds (check your network connectivity)"),
	})
	want := []api.ConnEvent{
		{Kind: "login", Name: "alice", Address: "[2001:db8::5]:4711"},
		{Kind: "login", Name: "alice", Address: "203.0.113.7:1194"},
		{Kind: "cert", Name: "bob", Address: "203.0.113.8:1194", Detail: "CRL has expired"},
		{Kind: "cert", Address: "203.0.113.9:1194", Detail: "self-signed certificate in certificate chain"},
		{Kind: "timeout", Address: "203.0.113.10:1194"},
	}
	for i := range ev {
		ev[i].Time = time.Time{}
	}
	if !slices.Equal(ev, want) {
		t.Errorf("got  %+v\nwant %+v", ev, want)
	}
}

func TestSettled(t *testing.T) {
	ev := []api.ConnEvent{{Time: time.Unix(100, 0)}, {Time: time.Unix(103, 0)}}
	if got := Settled(ev, time.Unix(104, 0)); len(got) != 1 {
		t.Errorf("settled = %+v", got)
	}
}

// Captured in a lab: two devices with alice's certificate, bob with only
// AES-128-CBC, a client whose tls-cipher the server does not have, bob going
// away without a word (and, on 2.7, sending from an address it may not use).
func TestRealPatterns(t *testing.T) {
	for _, file := range []string{"openvpn-2.7-patterns.log", "openvpn-2.6-patterns.log"} {
		count := map[string]int{}
		for _, e := range Parse(read(t, file)) {
			count[e.Kind]++
			switch e.Kind {
			case api.ConnOK:
				if e.Detail != "OpenVPN 2.7.10 on linux" {
					t.Errorf("%s: device %q", file, e.Detail)
				}
			case api.ConnDuplicate:
				if e.Name != "alice" && e.Name != "bob" {
					t.Errorf("%s: duplicate %+v", file, e)
				}
			case api.ConnCipher:
				if e.Name != "bob" || e.Detail != "AES-128-CBC" {
					t.Errorf("%s: cipher %+v", file, e)
				}
			case api.ConnTLS:
				if e.Name != "" || e.Detail != "no shared cipher" {
					t.Errorf("%s: tls %+v", file, e)
				}
			case api.ConnLost:
				if e.Name != "bob" {
					t.Errorf("%s: lost %+v", file, e)
				}
			case api.ConnSource:
				if e.Name != "bob" || e.Detail != "192.168.77.5" {
					t.Errorf("%s: source %+v", file, e)
				}
			default:
				t.Errorf("%s: unexpected %+v", file, e)
			}
		}
		if count[api.ConnCipher] != 1 || count[api.ConnLost] != 1 || count[api.ConnTLS] < 3 || count[api.ConnDuplicate] < 5 {
			t.Errorf("%s: %v", file, count)
		}
		// 2.6 logs a bad source address only at verb 4
		if want := file == "openvpn-2.7-patterns.log"; (count[api.ConnSource] > 0) != want {
			t.Errorf("%s: source %d", file, count[api.ConnSource])
		}
	}
}

func TestParsePatterns(t *testing.T) {
	ev := Parse([]mgmt.LogLine{
		line("udp4:203.0.113.5:4000 peer info: IV_VER=3.10.4"),
		line("udp4:203.0.113.5:4000 peer info: IV_PLAT=ios"),
		line("udp4:203.0.113.5:4000 peer info: IV_GUI_VER=net.openvpn.connect.ios_3.4.2-5440<script>"),
		line("udp4:203.0.113.5:4000 VERIFY OK: depth=0, CN=carol"),
		line("carol/udp4:203.0.113.5:4000 [carol] Peer Connection Initiated with [AF_INET]203.0.113.5:4000"),
		line("udp4:203.0.113.6:4001 OpenSSL: error:0A000102:SSL routines::unsupported protocol:"),
		line("udp4:203.0.113.6:4001 TLS Error: TLS handshake failed"),
		line("carol/udp4:203.0.113.5:4000 MULTI: bad source address from client [192.0.2.1], packet dropped"),
		line("carol/udp4:203.0.113.5:4000 [carol] Inactivity timeout (--ping-restart), restarting"),
		line("dave/203.0.113.11:5000 [dave] Peer Connection Initiated with [AF_INET]203.0.113.11:5000"),
		line("dave/203.0.113.11:5000 PUSH: No common cipher between server and client. Server data-ciphers: 'AES-256-GCM', client supports cipher 'BF-CBC'"),
	})
	want := []api.ConnEvent{
		{Kind: "connect", Name: "carol", Address: "203.0.113.5:4000", Detail: "OpenVPN 3.10.4 on ios, net.openvpn.connect.ios 3.4.2-5440script"},
		{Kind: "tls", Address: "203.0.113.6:4001", Detail: "unsupported protocol"},
		{Kind: "source", Name: "carol", Address: "203.0.113.5:4000", Detail: "192.0.2.1"},
		{Kind: "lost", Name: "carol", Address: "203.0.113.5:4000"},
		{Kind: "cipher", Name: "dave", Address: "203.0.113.11:5000", Detail: "BF-CBC"},
	}
	for i := range ev {
		ev[i].Time = time.Time{}
	}
	if !slices.Equal(ev, want) {
		t.Errorf("got  %+v\nwant %+v", ev, want)
	}
}
