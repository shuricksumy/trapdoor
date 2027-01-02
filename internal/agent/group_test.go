package agent

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/shuricksumy/trapdoor/internal/api"
	"github.com/shuricksumy/trapdoor/internal/config"
	"github.com/shuricksumy/trapdoor/internal/pki"
)

const groupConf = `port 1194
proto udp
dev tun
topology subnet
server 10.8.0.0 255.255.255.0
ca pki/ca.crt
cert pki/issued/server.crt
key pki/private/server.key
dh none
crl-verify crl.pem
tls-crypt ta.key
client-config-dir ccd
push "dhcp-option DNS 10.8.0.1"
management 127.0.0.1 2080
verb 3
`

// groupServer is a server behind its HTTP API; without conf it is not set up.
func groupServer(t *testing.T, conf string, change ...func(*config.Agent)) (c *Client, dir string, fm *fakeMgmt) {
	t.Helper()
	dir = t.TempDir()
	cfg := config.Agent{Token: "secret", OpenVPNDir: dir, PKIDir: filepath.Join(dir, "pki"), CCDDir: filepath.Join(dir, "ccd"),
		MgmtAddr: "127.0.0.1:2099", CRLCopies: []string{filepath.Join(dir, "crl.pem")}, Firewall: FirewallFile}
	for _, f := range change {
		f(&cfg)
	}
	var p pki.PKI
	if conf != "" {
		store, err := pki.Init(cfg.PKIDir, pki.InitOptions{}, pki.Options{CRLCopies: cfg.CRLCopies})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.Issue(context.Background(), pki.IssueRequest{Name: "server", Kind: pki.KindServer}); err != nil {
			t.Fatal(err)
		}
		p = store
		writeFiles(t, dir, map[string]string{"server.conf": conf, "ta.key": "static key\n", "ccd/.keep": ""})
	}
	fm = &fakeMgmt{}
	s := New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), p)
	s.mgmt, s.restartWait = fm, 50*time.Millisecond
	srv := httptest.NewServer(serve(s))
	t.Cleanup(srv.Close)
	return NewClient(srv.URL, "secret", 10*time.Second).Server(DefaultServerID), dir, fm
}

func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, data := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func fileText(t *testing.T, parts ...string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(parts...))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func joinReq(t *testing.T, main *Client) api.GroupJoin {
	t.Helper()
	st, err := main.GroupState(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return api.GroupJoin{Port: 1195, Proto: "tcp", Subnet: "10.9.0.0/24", State: st}
}

func TestGroup(t *testing.T) {
	ctx := context.Background()
	main, mainDir, _ := groupServer(t, groupConf)
	for _, n := range []string{"alice", "bob"} {
		if _, err := main.IssueCert(ctx, api.IssueCertRequest{Name: n}); err != nil {
			t.Fatal(err)
		}
	}
	writeFiles(t, mainDir, map[string]string{
		"ccd/alice":              "#TD_NOTE: PC at 10.8.0.11\nifconfig-push 10.8.0.11 255.255.255.0\npush \"route 192.168.5.0 255.255.255.0\"\n",
		"trapdoor-firewall.json": `{"enabled":true,"default":"deny","rules":[{"client":"alice","to":"10.8.0.0/24","action":"allow"},{"to":"10.8.0.1","action":"allow"},{"to":"192.168.5.0/24","action":"allow"}]}`,
	})

	member, dir, fm := groupServer(t, "")
	res, err := member.JoinGroup(ctx, joinReq(t, main))
	if err != nil || !res.Running {
		t.Fatalf("join: %+v, %v", res, err)
	}
	conf := fileText(t, dir, "server.conf")
	for _, want := range []string{"port 1195\n", "proto tcp-server\n", "server 10.9.0.0 255.255.255.0\n", "ca pki/ca.crt\n", "cert group-server.crt\n",
		"key group-server.key\n", "tls-crypt group-tls.key\n", "crl-verify crl.pem\n", "management 127.0.0.1 2099\n", `push "dhcp-option DNS 10.9.0.1"`, "client-config-dir ccd\n"} {
		if !strings.Contains(conf, want) {
			t.Errorf("server.conf has no %q:\n%s", want, conf)
		}
	}
	if got := fileText(t, dir, "ccd/alice"); got != "#TD_NOTE: PC at 10.8.0.11\nifconfig-push 10.9.0.11 255.255.255.0\npush \"route 192.168.5.0 255.255.255.0\"\n" {
		t.Errorf("ccd/alice:\n%s", got)
	}
	fw, err := member.Firewall(ctx)
	if err != nil || fmt.Sprint(fw.Policy.Rules[0].To, fw.Policy.Rules[1].To, fw.Policy.Rules[2].To) != fmt.Sprint("10.9.0.0/24", "10.9.0.1/32", "192.168.5.0/24") {
		t.Errorf("access rules: %+v, %v", fw.Policy, err)
	}
	if r := fileText(t, dir, "trapdoor-firewall.rules"); !strings.Contains(r, "-s 10.9.0.11/32 -d 10.9.0.0/24") {
		t.Errorf("rules:\n%s", r)
	}
	// No private key but the server's own.
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && filepath.Base(p) != "group-server.key" && strings.Contains(fileText(t, p), "PRIVATE KEY") {
			t.Errorf("a private key on the member: %s", p)
		}
		return nil
	})

	// Changes come from the main server only.
	_, issue := member.IssueCert(ctx, api.IssueCertRequest{Name: "carol"})
	_, revoke := member.RevokeCert(ctx, "alice")
	_, net := member.SetClientNetwork(ctx, "alice", api.ClientNetwork{})
	_, rules := member.SetFirewall(ctx, api.FirewallPolicy{Default: "allow"})
	for what, err := range map[string]error{"issue": issue, "revoke": revoke, "remove": member.RemoveCert(ctx, "alice"), "network": net, "rules": rules} {
		if !IsStatus(err, http.StatusConflict) {
			t.Errorf("%s on a member: %v, want 409", what, err)
		}
	}
	if n, err := member.KillName(ctx, "alice"); err != nil || n != 1 {
		t.Errorf("disconnect on a member: %d, %v", n, err)
	}

	// Revoke, remove and add on the main server.
	fm.killed = nil
	if _, err := main.RevokeCert(ctx, "alice"); err != nil {
		t.Fatal(err)
	}
	if err := main.RemoveCert(ctx, "bob"); err != nil {
		t.Fatal(err)
	}
	if _, err := main.IssueCert(ctx, api.IssueCertRequest{Name: "carol"}); err != nil {
		t.Fatal(err)
	}
	st, err := main.GroupState(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if info, err := member.Group(ctx); err != nil || !info.Member || info.Hash == st.Hash {
		t.Errorf("before: %+v, %v", info, err)
	}
	if _, err := member.SetGroupState(ctx, st); err != nil {
		t.Fatal(err)
	}
	if info, err := member.Group(ctx); err != nil || info.Hash != st.Hash {
		t.Errorf("after: %+v, %v; want %s", info, err, st.Hash)
	}
	if again, _ := main.GroupState(ctx); again.Hash != st.Hash {
		t.Error("the state's hash changes by itself")
	}
	if len(fm.killed) != 2 || !strings.Contains(fmt.Sprint(fm.killed), "alice") || !strings.Contains(fmt.Sprint(fm.killed), "bob") {
		t.Errorf("disconnected %v, want alice and bob", fm.killed)
	}
	if fileText(t, dir, "crl.pem") != fileText(t, mainDir, "crl.pem") {
		t.Error("the CRL OpenVPN reads is not the main server's")
	}
	if c, err := member.GetCert(ctx, "carol"); err != nil || c.Status != api.CertValid {
		t.Errorf("carol: %+v, %v", c, err)
	}
}

func TestGroupJoinRefused(t *testing.T) {
	ctx := context.Background()
	main, _, _ := groupServer(t, groupConf)
	good := joinReq(t, main)
	member, dir, _ := groupServer(t, "")
	writeFiles(t, dir, map[string]string{"pki/vars": "set_var EASYRSA_CERT_EXPIRE 90\n"})

	overlap, script, wide := good, good, good
	overlap.Subnet = "10.8.0.0/16"
	script.State.Seed.ServerConf += "client-connect /etc/openvpn/check.sh\n"
	wide.Subnet = "10.9.0.0/29"
	wide.State.CCD = map[string]string{"alice": "ifconfig-push 10.8.0.11 255.255.255.0\n"}
	for what, req := range map[string]api.GroupJoin{"same network": overlap, "a script": script, "a small network": wide} {
		if _, err := member.JoinGroup(ctx, req); err == nil {
			t.Errorf("joined with %s", what)
		}
		if _, err := os.Stat(filepath.Join(dir, "server.conf")); err == nil {
			t.Fatalf("server.conf written in spite of %s", what)
		}
	}
	// Nothing in the way of a good try, and the file from before is still there.
	if _, err := member.JoinGroup(ctx, good); err != nil {
		t.Fatalf("join after refusals: %v", err)
	}
	if !strings.Contains(fileText(t, dir, "pki/vars"), "90") {
		t.Error("pki/vars is gone")
	}
	if _, err := member.JoinGroup(ctx, good); !IsStatus(err, http.StatusConflict) {
		t.Errorf("joined twice: %v", err)
	}
	if _, err := member.GroupState(ctx); err == nil {
		t.Error("a member acts as main server")
	}
	if _, err := main.SetGroupState(ctx, good.State); !IsStatus(err, http.StatusConflict) {
		t.Errorf("a server with its own clients took others: %v", err)
	}
}

func TestGroupLeave(t *testing.T) {
	ctx := context.Background()
	main, mainDir, _ := groupServer(t, groupConf)
	if _, err := main.IssueCert(ctx, api.IssueCertRequest{Name: "alice"}); err != nil {
		t.Fatal(err)
	}
	writeFiles(t, mainDir, map[string]string{
		"ccd/alice":              "ifconfig-push 10.8.0.11 255.255.255.0\n",
		"trapdoor-firewall.json": `{"enabled":true,"default":"deny","rules":[{"client":"alice","to":"10.8.0.1","action":"allow"}]}`,
	})
	if err := main.LeaveGroup(ctx); !IsStatus(err, http.StatusConflict) {
		t.Errorf("the main server left: %v", err)
	}
	member, dir, fm := groupServer(t, "")
	if _, err := member.JoinGroup(ctx, joinReq(t, main)); err != nil {
		t.Fatal(err)
	}
	if err := member.LeaveGroup(ctx); err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(fm.sigs) != "[SIGTERM]" {
		t.Errorf("signals %v", fm.sigs)
	}
	for _, f := range []string{"server.conf", "ccd/alice", "pki/ca.crt", "pki/index.txt", "group-server.key", "group-tls.key", "trapdoor-firewall.json", "trapdoor-group.json"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err == nil {
			t.Errorf("%s is still there", f)
		}
	}
	if r := fileText(t, dir, "trapdoor-firewall.rules"); strings.Contains(r, "10.9.0.11") || strings.Contains(r, "DROP") {
		t.Errorf("access rules after leaving:\n%s", r)
	}
	if info, err := member.Group(ctx); err != nil || info.Member {
		t.Errorf("after: %+v, %v", info, err)
	}
	// It can join again.
	if _, err := member.JoinGroup(ctx, joinReq(t, main)); err != nil {
		t.Errorf("join again: %v", err)
	}
}

func TestGroupSettings(t *testing.T) {
	ctx := context.Background()
	main, mainDir, _ := groupServer(t, groupConf)
	if _, err := main.IssueCert(ctx, api.IssueCertRequest{Name: "alice"}); err != nil {
		t.Fatal(err)
	}
	member, dir, _ := groupServer(t, "")
	join := joinReq(t, main)
	join.Proto = "udp" // as the main one
	if _, err := member.JoinGroup(ctx, join); err != nil {
		t.Fatal(err)
	}
	give := func() api.GroupInfo {
		t.Helper()
		st, err := main.GroupState(ctx)
		if err != nil {
			t.Fatal(err)
		}
		info, err := member.SetGroupState(ctx, st)
		if err != nil || info.Hash != st.Hash {
			t.Fatalf("state: %+v, %v", info, err)
		}
		return info
	}
	raw := groupConf
	if _, err := member.SaveServerConfig(ctx, api.ServerConfigUpdate{Raw: &raw}); !IsStatus(err, http.StatusConflict) {
		t.Errorf("server.conf changed on a member: %v", err)
	}

	// A new DNS server on the main one; port and network stay the member's.
	if info := give(); info.RestartPending || info.ConfigError != "" {
		t.Errorf("nothing changed: %+v", info)
	}
	writeFiles(t, mainDir, map[string]string{"server.conf": groupConf + "push \"dhcp-option DNS 9.9.9.9\"\n"})
	if info := give(); !info.RestartPending || info.ConfigError != "" {
		t.Errorf("after a change: %+v", info)
	}
	conf := fileText(t, dir, "server.conf")
	for _, want := range []string{"DNS 9.9.9.9", "port 1195\n", "server 10.9.0.0 255.255.255.0\n"} {
		if !strings.Contains(conf, want) {
			t.Errorf("server.conf has no %q:\n%s", want, conf)
		}
	}

	// Settings that cannot work there do not hold up a revocation.
	writeFiles(t, mainDir, map[string]string{"server.conf": groupConf + "client-connect /etc/openvpn/check.sh\n"})
	if _, err := main.RevokeCert(ctx, "alice"); err != nil {
		t.Fatal(err)
	}
	if info := give(); info.ConfigError == "" {
		t.Errorf("a script was taken over: %+v", info)
	}
	if c, err := member.GetCert(ctx, "alice"); err != nil || c.Status != api.CertRevoked {
		t.Errorf("alice: %+v, %v", c, err)
	}
	if fileText(t, dir, "server.conf") != conf {
		t.Error("server.conf changed")
	}
}

// The key file is the member's, what follows it is the main server's.
func TestGroupKeyOptions(t *testing.T) {
	ctx := context.Background()
	main, mainDir, _ := groupServer(t, groupConf)
	for line, want := range map[string]string{
		"tls-crypt-v2 ta.key force-cookie":     "tls-crypt-v2 group-tls.key force-cookie",
		"tls-crypt-v2 ta.key":                  "tls-crypt-v2 group-tls.key",
		"tls-auth ta.key 0 # the server's":     "tls-auth group-tls.key 0",
		"tls-auth ta.key 1":                    "tls-auth group-tls.key 1",
		"tls-auth ta.key":                      "tls-auth group-tls.key",
		"tls-auth \"ta.key\"\nkey-direction 0": "tls-auth group-tls.key\nkey-direction 0",
		"tls-crypt ta.key \"a b\"":             "tls-crypt group-tls.key \"a b\"",
	} {
		writeFiles(t, mainDir, map[string]string{"server.conf": strings.Replace(groupConf, "tls-crypt ta.key", line, 1)})
		member, dir, _ := groupServer(t, "")
		if _, err := member.JoinGroup(ctx, joinReq(t, main)); err != nil {
			t.Errorf("%s: %v", line, err)
			continue
		}
		if got := fileText(t, dir, "server.conf"); !strings.Contains(got, "\n"+want+"\n") {
			t.Errorf("%s: want %q in\n%s", line, want, got)
		}
	}
}

// A member from before an update asks for the settings again.
func TestGroupRulesChanged(t *testing.T) {
	ctx := context.Background()
	main, _, _ := groupServer(t, groupConf)
	member, dir, _ := groupServer(t, "")
	req := joinReq(t, main)
	if _, err := member.JoinGroup(ctx, req); err != nil {
		t.Fatal(err)
	}
	if info, err := member.Group(ctx); err != nil || info.Hash != req.State.Hash {
		t.Fatalf("after joining: %+v, %v", info, err)
	}
	writeFiles(t, dir, map[string]string{"trapdoor-group.json": fmt.Sprintf(`{"hash":%q,"subnet":"10.9.0.0/24"}`, req.State.Hash)})
	if info, err := member.Group(ctx); err != nil || info.Hash != "" || !info.Member {
		t.Errorf("from before: %+v, %v", info, err)
	}
	if info, err := member.SetGroupState(ctx, req.State); err != nil || info.Hash != req.State.Hash {
		t.Errorf("taken again: %+v, %v", info, err)
	}
}

// Own scripts go to a member only when its node allows it and has the files.
func TestGroupCustomLines(t *testing.T) {
	ctx := context.Background()
	script := filepath.Join(t.TempDir(), "check.sh")
	if err := os.Chmod(filepath.Dir(script), 0o755); err != nil {
		t.Fatal(err)
	}
	conf := groupConf + "script-security 2\nclient-connect " + script + "\n"
	main, mainDir, _ := groupServer(t, conf)
	allow := func(c *config.Agent) { c.GroupCustom = true }

	no, _, _ := groupServer(t, "")
	if _, err := no.JoinGroup(ctx, joinReq(t, main)); err == nil || !strings.Contains(err.Error(), "TD_GROUP_CUSTOM_CONFIG=on") {
		t.Errorf("a node that does not allow it: %v", err)
	}
	member, dir, _ := groupServer(t, "", allow)
	if _, err := member.JoinGroup(ctx, joinReq(t, main)); err == nil || !strings.Contains(err.Error(), script+" is missing") {
		t.Errorf("without the script: %v", err)
	}
	if err := os.WriteFile(script, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := member.JoinGroup(ctx, joinReq(t, main)); err != nil {
		t.Fatal(err)
	}
	if got := fileText(t, dir, "server.conf"); !strings.Contains(got, "client-connect "+script+"\n") {
		t.Errorf("server.conf:\n%s", got)
	}

	// A new line with a missing file: the old settings stay until it is there.
	second := filepath.Join(filepath.Dir(script), "second.sh")
	writeFiles(t, mainDir, map[string]string{"server.conf": conf + "tls-verify " + second + "\n"})
	give := func() api.GroupInfo {
		t.Helper()
		st, err := main.GroupState(ctx)
		if err != nil {
			t.Fatal(err)
		}
		info, err := member.SetGroupState(ctx, st)
		if err != nil {
			t.Fatal(err)
		}
		return info
	}
	if info := give(); !strings.Contains(info.ConfigError, second) || strings.Contains(fileText(t, dir, "server.conf"), "tls-verify") {
		t.Errorf("taken over without the file: %+v", info)
	}
	if err := os.WriteFile(second, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if info := give(); info.ConfigError != "" || !info.RestartPending || !strings.Contains(fileText(t, dir, "server.conf"), "tls-verify "+second) {
		t.Errorf("with the file: %+v", info)
	}
}

// An outside CA: its lines stay, and the node's admin keeps its files there.
func TestGroupOutsideCA(t *testing.T) {
	ctx := context.Background()
	outside := func() pki.Snapshot {
		t.Helper()
		p, err := pki.Init(filepath.Join(t.TempDir(), "pki"), pki.InitOptions{}, pki.Options{})
		if err != nil {
			t.Fatal(err)
		}
		if err := p.GenCRL(ctx); err != nil {
			t.Fatal(err)
		}
		snap, err := p.Snapshot(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return snap
	}
	company, other := outside(), outside()
	allow := func(c *config.Agent) { c.GroupCustom = true }
	main, mainDir, _ := groupServer(t, groupConf)
	own := fileText(t, mainDir, "pki/ca.crt")
	files := map[string]string{"copy.crt": own, "both.crt": own + string(company.CA), "company.crt": string(company.CA), "company-crl.pem": string(company.CRL)}
	writeFiles(t, mainDir, files)
	trust := func(ca, crl string) {
		t.Helper()
		conf := strings.Replace(strings.Replace(groupConf, "ca pki/ca.crt", "ca "+ca, 1), "crl-verify crl.pem", "crl-verify "+crl, 1)
		writeFiles(t, mainDir, map[string]string{"server.conf": conf})
	}

	// Refused, whatever the node allows.
	for ca, want := range map[string]string{"both.crt": "only outside ones", "gone.crt": "are not known", "company.crt\ncapath pki": "are not known"} {
		trust(ca, "company-crl.pem")
		member, _, _ := groupServer(t, "", allow)
		if _, err := member.JoinGroup(ctx, joinReq(t, main)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, want %q", ca, err, want)
		}
	}
	// A copy of trapdoor's CA is no outside one.
	trust("copy.crt", "crl.pem")
	plain, dir, _ := groupServer(t, "")
	if _, err := plain.JoinGroup(ctx, joinReq(t, main)); err != nil || !strings.Contains(fileText(t, dir, "server.conf"), "ca pki/ca.crt\n") {
		t.Errorf("a copy of the own CA: %v", err)
	}

	trust("company.crt", "company-crl.pem")
	no, _, _ := groupServer(t, "")
	if _, err := no.JoinGroup(ctx, joinReq(t, main)); err == nil || !strings.Contains(err.Error(), "TD_GROUP_CUSTOM_CONFIG=on") {
		t.Errorf("a node that does not allow it: %v", err)
	}
	member, dir, _ := groupServer(t, "", allow)
	for _, step := range []struct {
		files map[string]string
		want  string
	}{
		{nil, `"ca" line is missing`},
		{map[string]string{"company.crt": string(other.CA)}, "other certificates"},
		{map[string]string{"company.crt": string(company.CA)}, "company-crl.pem is missing"},
		{map[string]string{"company-crl.pem": "half a file"}, "crl-verify"},
		{map[string]string{"company-crl.pem": string(company.CRL)}, ""},
	} {
		writeFiles(t, dir, step.files)
		req := joinReq(t, main)
		if n, err := member.CheckGroup(ctx, api.GroupCheck{Server: DefaultServerID, State: req.State}); err != nil || !n.OutsideCA || len(n.Files) != 2 || n.Ready != (step.want == "") {
			t.Errorf("needs, want %q: %+v, %v", step.want, n, err)
		}
		_, err := member.JoinGroup(ctx, req)
		if step.want == "" && err != nil || step.want != "" && (err == nil || !strings.Contains(err.Error(), step.want)) {
			t.Fatalf("%v, want %q", err, step.want)
		}
	}
	for c, want := range map[*Client]bool{main: true, member: true, plain: false} {
		if info, err := c.ServerInfo(ctx); err != nil || info.OutsideCA != want {
			t.Errorf("outside CA %v, want %v: %v", info.OutsideCA, want, err)
		}
	}
	conf := fileText(t, dir, "server.conf")
	for _, want := range []string{"ca company.crt\n", "crl-verify company-crl.pem\n", "cert group-server.crt\n"} {
		if !strings.Contains(conf, want) {
			t.Errorf("no %q in server.conf:\n%s", want, conf)
		}
	}
	// trapdoor's own changes leave the outside CA's list alone.
	if _, err := main.IssueCert(ctx, api.IssueCertRequest{Name: "alice"}); err != nil {
		t.Fatal(err)
	}
	if _, err := main.RevokeCert(ctx, "alice"); err != nil {
		t.Fatal(err)
	}
	st, err := main.GroupState(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if info, err := member.SetGroupState(ctx, st); err != nil || info.ConfigError != "" {
		t.Errorf("state: %+v, %v", info, err)
	}
	if fileText(t, dir, "company-crl.pem") != string(company.CRL) || fileText(t, dir, "company.crt") != string(company.CA) {
		t.Error("the outside CA's files were changed")
	}
	// Leaving keeps the admin's files, too.
	if err := member.LeaveGroup(ctx); err != nil {
		t.Fatal(err)
	}
	if fileText(t, dir, "company-crl.pem") != string(company.CRL) {
		t.Error("the outside CRL is gone after leaving")
	}

	// Where trapdoor writes its own list, an outside one would be lost.
	writeFiles(t, mainDir, map[string]string{"x/crl.pem": string(company.CRL)})
	trust("company.crt", "x/crl.pem")
	clash, dir, _ := groupServer(t, "", func(c *config.Agent) {
		c.GroupCustom = true
		c.CRLCopies = append(c.CRLCopies, filepath.Join(c.OpenVPNDir, "x/crl.pem"))
	})
	writeFiles(t, dir, map[string]string{"company.crt": string(company.CA), "x/crl.pem": string(company.CRL)})
	if _, err := clash.JoinGroup(ctx, joinReq(t, main)); err == nil || !strings.Contains(err.Error(), "in another file") {
		t.Errorf("a file trapdoor writes: %v", err)
	}
}

// What the web UI shows before a server is added: the same answers as joining,
// and nothing is changed.
func TestGroupNeeds(t *testing.T) {
	ctx := context.Background()
	scripts := t.TempDir()
	if err := os.Chmod(scripts, 0o755); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(scripts, "check.sh")
	main, mainDir, _ := groupServer(t, groupConf)
	node := t.TempDir()
	allow := func(c *config.Agent) { c.GroupCustom = true }
	no, _, _ := groupServer(t, "")
	yes, dir, _ := groupServer(t, "", allow)
	check := func(c *Client, id string) api.GroupNeeds {
		t.Helper()
		st, err := main.GroupState(ctx)
		if err != nil {
			t.Fatal(err)
		}
		req := api.GroupCheck{Server: DefaultServerID, State: st}
		if id != "" {
			req.Server, req.ID = "", id
		}
		n, err := c.CheckGroup(ctx, req)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := check(no, ""); !n.Ready || n.Custom || n.OutsideCA || len(n.Files) != 0 {
		t.Errorf("an ordinary group: %+v", n)
	}

	writeFiles(t, mainDir, map[string]string{"server.conf": groupConf + "script-security 2\nclient-connect " + script + "\nup ./up.sh\n"})
	n := check(no, "")
	if n.Ready || n.Allowed || !n.Custom || len(n.Files) != 2 || n.Files[0].Path != script || !strings.Contains(n.Files[0].Problem, "missing") {
		t.Errorf("nothing there: %+v", n)
	}
	if err := os.WriteFile(script, []byte("#!/bin/sh\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeFiles(t, dir, map[string]string{"up.sh": "#!/bin/sh\n"})
	if err := os.Chmod(filepath.Join(dir, "up.sh"), 0o755); err != nil {
		t.Fatal(err)
	}
	if n := check(yes, ""); n.Ready || !n.Allowed || len(n.Files) != 2 || !strings.Contains(n.Files[0].Problem, "chmod 755") || n.Files[1].Problem != "" {
		t.Errorf("not executable: %+v", n)
	}
	if err := os.Chmod(script, 0o755); err != nil {
		t.Fatal(err)
	}
	if n := check(yes, ""); !n.Ready {
		t.Errorf("all there: %+v", n)
	}
	// A new server's folder is made when it is added: only full paths can work.
	cfg := config.Agent{Token: "secret", OpenVPNDir: dir, PKIDir: filepath.Join(dir, "pki"), MgmtAddr: "127.0.0.1:2099", OpenVPNServersDir: node, GroupCustom: true}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	h := NewHost("secret", log, New(cfg, log, nil))
	h.EnableOpenVPN(cfg, nil)
	srv := httptest.NewServer(h.Handler())
	defer srv.Close()
	if n := check(NewClient(srv.URL, "secret", 10*time.Second), "ovpn0"); n.Ready || n.Files[0].Problem != "" || !strings.Contains(n.Files[1].Problem, "full path") {
		t.Errorf("a new server: %+v", n)
	}
	if left, _ := os.ReadDir(node); len(left) != 0 {
		t.Errorf("the check made %v", left)
	}
	// Lines that are left out are named; the addresses' file only without the setting.
	writeFiles(t, mainDir, map[string]string{"server.conf": groupConf + "status s.log\nifconfig-pool-persist sub/ipp.txt\nstatus t.log\n"})
	if n := check(no, ""); !n.Ready || strings.Join(n.LeftOut, " ") != "status ifconfig-pool-persist" {
		t.Errorf("left out: %+v", n)
	}
	if n := check(yes, ""); n.Ready || strings.Join(n.LeftOut, " ") != "status" || len(n.Files) != 1 {
		t.Errorf("without the folder: %+v", n)
	}
	writeFiles(t, dir, map[string]string{"sub/.keep": ""})
	if n := check(yes, ""); !n.Ready || len(n.Files) != 0 {
		t.Errorf("with the folder: %+v", n)
	}
	if _, err := yes.JoinGroup(ctx, joinReq(t, main)); err != nil {
		t.Fatal(err)
	}
	if got := fileText(t, dir, "server.conf"); !strings.Contains(got, "\nifconfig-pool-persist sub/ipp.txt\n") || strings.Contains(got, "\nstatus ") {
		t.Errorf("server.conf:\n%s", got)
	}

	writeFiles(t, mainDir, map[string]string{"server.conf": groupConf + "<ca>\nx\n</ca>\n"})
	if n := check(yes, ""); n.Ready || !strings.Contains(n.Problem, "keep it in a file") {
		t.Errorf("an inline block: %+v", n)
	}
}
