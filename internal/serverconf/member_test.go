package serverconf

import (
	"net/netip"
	"strings"
	"testing"
)

func TestForMember(t *testing.T) {
	from, to := netip.MustParsePrefix("10.8.0.0/24"), netip.MustParsePrefix("10.9.0.0/24")
	raw := `# 10.8.0.1 in a comment
port 1194
local 203.0.113.5
ca /etc/old/ca.crt
server 10.8.0.0 255.255.255.0
push "dhcp-option DNS 10.8.0.1"
push "route 192.168.10.0 255.255.255.0"
route 10.80.0.0 255.255.0.0
management 127.0.0.1 2080
`
	got, err := ForMember(raw, from, to, map[string][]string{"ca": {"ca pki/ca.crt"}, "management": {"management 127.0.0.1 2081"}, "user": {"user nobody"}})
	if err != nil {
		t.Fatal(err)
	}
	want := `# 10.8.0.1 in a comment
port 1194
ca pki/ca.crt
server 10.9.0.0 255.255.255.0
push "dhcp-option DNS 10.9.0.1"
push "route 192.168.10.0 255.255.255.0"
route 10.80.0.0 255.255.0.0
management 127.0.0.1 2081
`
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	for _, bad := range []string{"<ca>\nx\n</ca>", "client-connect /x.sh", "plugin /x.so", `auth-user-pass-verify "/x.sh" via-file`, "tls-verify /x"} {
		if _, err := ForMember(bad+"\n", from, to, nil); err == nil {
			t.Errorf("%q was copied", strings.Split(bad, "\n")[0])
		}
	}
}

func TestMoveAddrs(t *testing.T) {
	p := netip.MustParsePrefix
	for _, c := range []struct{ in, from, to, want string }{
		{"ifconfig-push 10.8.0.11 255.255.255.0", "10.8.0.0/24", "10.9.0.0/24", "ifconfig-push 10.9.0.11 255.255.255.0"},
		{"10.8.3.7", "10.8.0.0/16", "172.16.0.0/16", "172.16.3.7"},
		{"10.8.0.11 110.8.0.11", "10.8.0.0/24", "10.9.1.0/24", "10.9.1.11 110.8.0.11"},
		{"10.8.0.200", "10.8.0.0/24", "10.9.0.0/25", ""},
	} {
		got, err := MoveAddrs(c.in, p(c.from), p(c.to))
		if c.want == "" && err == nil || c.want != "" && got != c.want {
			t.Errorf("%s: %q, %v", c.in, got, err)
		}
	}
}
