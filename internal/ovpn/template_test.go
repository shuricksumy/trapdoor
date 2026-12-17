package ovpn

import (
	"strings"
	"testing"

	"github.com/shuricksumy/trapdoor/internal/serverconf"
)

const goodTemplate = `client
dev tun
proto udp
remote vpn.example.com 1194
nobind
verb 3
`

func messages(ps []serverconf.Problem) (errs, warns []string) {
	for _, p := range ps {
		if p.Error {
			errs = append(errs, p.Message)
		} else {
			warns = append(warns, p.Message)
		}
	}
	return
}

func TestCheckTemplate(t *testing.T) {
	server := "port 1194\nproto udp\nserver 10.8.0.0 255.255.255.0\n"
	tests := []struct {
		name, raw, server string
		wantErr, wantWarn string // substrings; "" = none of that kind
	}{
		{"good", goodTemplate, server, "", ""},
		{"empty", "  \n", server, "empty", ""},
		{"no remote", "client\ndev tun\n", server, "no remote", ""},
		{"connection block counts as remote", "client\n<connection>\nremote vpn.example.com 1194 udp\n</connection>\n", server, "", ""},
		{"bad port", "client\nremote vpn.example.com 99999\n", server, "not a port", ""},
		{"remote without host", "client\nremote\n", server, "needs a host", ""},
		{"inline ca", goodTemplate + "<ca>\nxxx\n</ca>\n", server, "<ca> is added", ""},
		{"tls-crypt option", goodTemplate + "tls-crypt ta.key\n", server, "tls-crypt is added", ""},
		{"unclosed block", goodTemplate + "<connection>\nremote a 1\n", server, "not closed", ""},
		{"no client line", "dev tun\nremote vpn.example.com 1194\n", server, "", "no client line"},
		{"port differs", strings.Replace(goodTemplate, "1194", "443", 1), server, "", "port 443"},
		{"proto differs", strings.Replace(goodTemplate, "proto udp", "proto tcp-client", 1), server, "", "tcp-client"},
		{"udp+tcp server, no proto warning", strings.Replace(goodTemplate, "proto udp", "proto tcp-client", 1),
			"port 1194\nproto udp\nlocal * 1194 udp\nlocal * 1194 tcp-server\n", "", ""},
		{"no server.conf yet", strings.Replace(goodTemplate, "1194", "443", 1), "", "", ""},
		{"comments ignored", "# ca x\n; tls-crypt y\n" + goodTemplate, server, "", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			errs, warns := messages(CheckTemplate(tc.raw, tc.server))
			check := func(kind string, got []string, want string) {
				joined := strings.Join(got, " | ")
				if want == "" && len(got) > 0 {
					t.Errorf("unexpected %s: %s", kind, joined)
				}
				if want != "" && !strings.Contains(joined, want) {
					t.Errorf("%s %q not in %q", kind, want, joined)
				}
			}
			check("error", errs, tc.wantErr)
			check("warning", warns, tc.wantWarn)
		})
	}
}
