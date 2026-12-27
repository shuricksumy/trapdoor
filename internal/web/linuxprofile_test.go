package web

import (
	"strings"
	"testing"
)

func TestLinuxProfile(t *testing.T) {
	in := "client\n# auth-user-pass\nauth-user-pass\nauth-nocache\n<ca>\nauth-user-pass\n</ca>\n"
	want := "client\n# auth-user-pass\nauth-user-pass /etc/openvpn/client/office.router.pass\nauth-nocache\n<ca>\nauth-user-pass\n</ca>\n"
	if got := string(linuxProfile([]byte(in), "office.router")); got != want {
		t.Errorf("got:\n%s", got)
	}
	// a path of the template's own is replaced: the steps name this one
	if got := string(linuxProfile([]byte("auth-user-pass  login.txt\r\n"), "a")); !strings.HasPrefix(got, "auth-user-pass /etc/openvpn/client/a.pass") {
		t.Errorf("own path: %q", got)
	}
	// certificate only: nothing to change
	if in := "client\nremote vpn.example.com 1194\n"; string(linuxProfile([]byte(in), "a")) != in {
		t.Error("changed a profile without a login")
	}
}
