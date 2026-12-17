package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shuricksumy/trapdoor/internal/api"
)

func TestClientTemplateEdit(t *testing.T) {
	srv, _, dir := confServer(t)
	const base = "/v1/servers/openvpn/client-template"

	// Before setup there is no template: empty, no problems.
	var tmpl api.ClientTemplate
	if code := call(t, srv, "GET", base, nil, &tmpl); code != 200 || tmpl.Raw != "" || len(tmpl.Problems) != 0 {
		t.Fatalf("get empty = %d %+v", code, tmpl)
	}

	first := "client\ndev tun\nproto udp\nremote vpn.example.com 1194\n"
	if err := os.WriteFile(filepath.Join(dir, "client-template.txt"), []byte(first), 0o644); err != nil {
		t.Fatal(err)
	}
	if code := call(t, srv, "GET", base, nil, &tmpl); code != 200 || tmpl.Raw != first || len(tmpl.Problems) != 0 {
		t.Fatalf("get = %d %+v", code, tmpl)
	}

	// Check reports errors and warnings without saving.
	var chk api.ConfigCheck
	if code := call(t, srv, "POST", base+"/check", api.ClientTemplateUpdate{Raw: "client\n"}, &chk); code != 200 || len(chk.Problems) == 0 || !chk.Problems[0].Error {
		t.Errorf("check no remote = %d %+v", code, chk)
	}
	if call(t, srv, "POST", base+"/check", api.ClientTemplateUpdate{Raw: strings.Replace(first, "1194", "443", 1)}, &chk); len(chk.Problems) != 1 || chk.Problems[0].Error {
		t.Errorf("check other port: %+v", chk.Problems)
	}

	// Errors block saving.
	if code := call(t, srv, "PUT", base, api.ClientTemplateUpdate{BaseVersion: tmpl.Version, Raw: first + "<ca>\nx\n</ca>\n"}, nil); code != 422 {
		t.Errorf("save with <ca> = %d, want 422", code)
	}

	// Save: new content, backup of the old one; server.conf is untouched.
	second := strings.Replace(first, "vpn.example.com 1194", "203.0.113.10 443", 1)
	var saved api.ClientTemplate
	if code := call(t, srv, "PUT", base, api.ClientTemplateUpdate{BaseVersion: tmpl.Version, Raw: second}, &saved); code != 200 || saved.Raw != second || saved.Version == tmpl.Version {
		t.Fatalf("save = %d %+v", code, saved)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "client-template.txt")); string(data) != second {
		t.Errorf("file = %q", data)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "server.conf")); string(data) != goodConf {
		t.Errorf("server.conf changed: %q", data)
	}

	// The old version is stale now.
	if code := call(t, srv, "PUT", base, api.ClientTemplateUpdate{BaseVersion: tmpl.Version, Raw: first}, nil); code != 409 {
		t.Errorf("stale save = %d, want 409", code)
	}

	var backups []api.ConfigBackup
	if code := call(t, srv, "GET", base+"/backups", nil, &backups); code != 200 || len(backups) != 1 || !strings.HasPrefix(backups[0].Name, "client-template.txt.") {
		t.Fatalf("backups = %d %+v", code, backups)
	}
	var b struct{ Raw string }
	if code := call(t, srv, "GET", base+"/backups/"+backups[0].Name, nil, &b); code != 200 || b.Raw != first {
		t.Errorf("backup = %d %q", code, b.Raw)
	}
	if code := call(t, srv, "GET", base+"/backups/server.conf.20250101-000000", nil, nil); code != 404 {
		t.Errorf("other file's backup = %d, want 404", code)
	}
	// server.conf's backup list does not show template backups.
	if code := call(t, srv, "GET", "/v1/servers/openvpn/server/backups", nil, &backups); code != 200 || len(backups) != 0 {
		t.Errorf("server.conf backups = %d %+v", code, backups)
	}
}
