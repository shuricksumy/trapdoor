package serverconf

import (
	"errors"
	"net/netip"
	"os"
	"path/filepath"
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
	got, err := ForMember(raw, from, to, map[string][]string{"ca": {"ca pki/ca.crt"}, "management": {"management 127.0.0.1 2081"}, "user": {"user nobody"}}, false)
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
	for _, bad := range []string{"<ca>\nx\n</ca>", "client-connect /x.sh", "plugin /x.so", `auth-user-pass-verify "/x.sh" via-file`, "tls-verify /x",
		// other spellings OpenVPN accepts
		"client-connect\t/x.sh", "--client-connect /x.sh", `"client-connect" /x.sh`, "setenv opt client-connect /x.sh", `setenv opt "--up" /x.sh`,
		"config ccd/alice", "  --plugin '/x.so'", "\ufeffup /x.sh", "dns-updown /x.sh", "iproute /x", "engine /x.so", "pkcs11-providers /x.so", `up "/x`, "pkcs12 x.p12"} {
		if got, err := ForMember(bad+"\n", from, to, nil, false); err == nil {
			t.Errorf("%q was copied: %q", bad, got)
		}
	}
	for _, good := range []string{"# client-connect /x.sh", "; up /x", "setenv UP /x.sh", "engine rdrand", "providers legacy default", "push \"route 1.2.3.0 255.255.255.0\" # up", "dns-updown disable"} {
		if got, err := ForMember(good+"\n", from, to, nil, false); err != nil || got != good+"\n" {
			t.Errorf("%q: %q, %v", good, got, err)
		}
	}
	// A directive of trapdoor's is replaced in every spelling.
	got, err = ForMember("--ca /x\nca\t/y\nsetenv opt ca /z\n", from, to, map[string][]string{"ca": {"ca pki/ca.crt"}}, false)
	if err != nil || got != "ca pki/ca.crt\n" {
		t.Errorf("ca: %q, %v", got, err)
	}
}

func TestForMemberCustom(t *testing.T) {
	from, to := netip.MustParsePrefix("10.8.0.0/24"), netip.MustParsePrefix("10.9.0.0/24")
	set := map[string][]string{"auth-user-pass-verify": {"auth-user-pass-verify OURS via-file"}}
	own := `auth-user-pass-verify "/usr/local/bin/trapdoor auth-verify --ccd /etc/openvpn/ccd" via-file`
	mine := `auth-user-pass-verify "/etc/openvpn/login.sh 10.8.0.1" via-env`
	raw := own + "\nclient-connect /etc/openvpn/check.sh\nplugin /x.so \"a b\"\n" + mine + "\n"
	got, err := ForMember(raw, from, to, set, true)
	want := "auth-user-pass-verify OURS via-file\nclient-connect /etc/openvpn/check.sh\nplugin /x.so \"a b\"\n" + strings.ReplaceAll(mine, "10.8.", "10.9.") + "\n"
	if err != nil || got != want {
		t.Errorf("got:\n%s%v\nwant:\n%s", got, err, want)
	}
	// trapdoor's own check is no custom line.
	if got, err := ForMember(own+"\n", from, to, set, false); err != nil || got != "auth-user-pass-verify OURS via-file\n" {
		t.Errorf("own check: %q, %v", got, err)
	}
	if _, err := ForMember("client-connect /x\n", from, to, set, false); !errors.Is(err, ErrCustom) {
		t.Errorf("not allowed: %v", err)
	}
	if _, err := ForMember("pkcs12 /x\n", from, to, set, true); err == nil {
		t.Error("pkcs12 was copied")
	}
}

func TestCheckCustom(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(name, data string, perm os.FileMode) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(data), perm); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(p, perm); err != nil {
			t.Fatal(err)
		}
		return p
	}
	ok, plain := write("ok.sh", "#!/bin/sh\n", 0o755), write("plain.sh", "#!/bin/sh\n", 0o644)
	so, conf := write("x.so", "", 0o644), write("x.conf", "", 0o600)
	for _, c := range []struct{ raw, want string }{
		{"port 1194\n# up /gone.sh", ""},
		{"client-connect " + ok, ""},
		{"client-connect ok.sh", ""}, // in OpenVPN's folder
		{`client-connect "` + ok + ` /var/log/made-later.log"`, ""},
		{"client-connect /gone.sh", "/gone.sh is missing"},
		{"setenv opt client-connect /gone.sh", "/gone.sh is missing"},
		{"tls-verify " + plain, "is not executable"},
		{"up " + dir, "is not a file"},
		{`up "/bin/sh ` + plain + `"`, ""},
		{`up "/bin/sh -e /gone.sh"`, "/gone.sh is missing"},
		{"plugin " + so + ` "` + conf + ` x"`, ""},
		{"plugin " + so + ` "/gone.conf x"`, "/gone.conf is missing"},
		{"plugin /gone.so", "/gone.so is missing"},
		{"plugin auth.so", "full path"},
		{"plugin", "names no file"},
		{"config gone.conf", "gone.conf is missing"},
		{"up", "cannot be read"},
		{"up " + ok + "\nchroot /jail", "chroot"},
		{"chroot /jail", ""},
		{"up " + ok + "\nscript-security 1", "script-security 2"},
		{"plugin " + so + "\nscript-security 1", ""},
	} {
		got := strings.Join(CheckCustom("script-security 2\n"+c.raw+"\n", dir), "; ")
		if c.want == "" && got != "" || !strings.Contains(got, c.want) {
			t.Errorf("%q: %q, want %q", c.raw, got, c.want)
		}
	}
}

func TestCannotRun(t *testing.T) {
	// A user that owns nothing here.
	other := account{name: "nobody", uid: 4000000001, gid: 4000000001}
	dir := t.TempDir()
	p := filepath.Join(dir, "x.sh")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		file, folder os.FileMode
		want         string
	}{{0o700, 0o755, "who may not"}, {0o711, 0o755, "who may not"}, {0o755, 0o700, "cannot enter the folder"}} {
		if err := errors.Join(os.Chmod(p, c.file), os.Chmod(dir, c.folder)); err != nil {
			t.Fatal(err)
		}
		if got := other.cannotRun(p); !strings.Contains(got, c.want) {
			t.Errorf("%o in %o: %q, want %q", c.file, c.folder, got, c.want)
		}
		if got := (account{}).cannotRun(p); got != "" {
			t.Errorf("root: %q", got)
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
