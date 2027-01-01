package agent

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/shuricksumy/trapdoor/internal/config"
	"github.com/shuricksumy/trapdoor/internal/pki"
)

// twoNodes is node 1's PKI and a server on node 2 that gets copies of it.
type twoNodes struct {
	t    *testing.T
	main *pki.Store
	from string // node 1's PKI
	dir  string // node 2's OpenVPN folder
	s    *Server
	fm   *fakeMgmt
	log  *bytes.Buffer
}

func newTwoNodes(t *testing.T, cfg config.Agent) *twoNodes {
	t.Helper()
	n := &twoNodes{t: t, from: filepath.Join(t.TempDir(), "pki"), dir: t.TempDir(), fm: &fakeMgmt{}, log: &bytes.Buffer{}}
	var err error
	if n.main, err = pki.Init(n.from, pki.InitOptions{}, pki.Options{}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []string{"alice", "bob", "carol"} {
		n.do(func() error {
			_, err := n.main.Issue(context.Background(), pki.IssueRequest{Name: c})
			return err
		})
	}
	n.write("server.conf", "server 10.9.0.0 255.255.255.0\ntopology subnet\nclient-config-dir ccd\ncrl-verify crl.pem\n")
	n.write("ccd/alice", "ifconfig-push 10.9.0.11 255.255.255.0\n")
	n.copyPKI()
	n.write("crl.pem", n.read("pki/crl.pem"))
	cfg.Token, cfg.OpenVPNDir, cfg.PKIDir, cfg.CCDDir = "secret", n.dir, filepath.Join(n.dir, "pki"), filepath.Join(n.dir, "ccd")
	cfg.CRLCopies = []string{filepath.Join(n.dir, "crl.pem")}
	p, err := pki.Open(cfg.PKIDir, pki.Options{CRLCopies: cfg.CRLCopies})
	if err != nil {
		t.Fatal(err)
	}
	n.s = New(cfg, slog.New(slog.NewTextHandler(n.log, nil)), p)
	n.s.mgmt, n.s.restartWait = n.fm, 50*time.Millisecond
	n.look()
	return n
}

func (n *twoNodes) do(fn func() error) {
	n.t.Helper()
	if err := fn(); err != nil {
		n.t.Fatal(err)
	}
}

func (n *twoNodes) write(name, data string) {
	n.t.Helper()
	p := filepath.Join(n.dir, name)
	n.do(func() error { return os.MkdirAll(filepath.Dir(p), 0o755) })
	n.do(func() error { return os.WriteFile(p, []byte(data), 0o644) })
}

func (n *twoNodes) read(name string) string {
	n.t.Helper()
	data, err := os.ReadFile(filepath.Join(n.dir, name))
	if err != nil {
		n.t.Fatal(err)
	}
	return string(data)
}

// copyPKI copies node 1's PKI over node 2's, except the named files.
func (n *twoNodes) copyPKI(except ...string) {
	n.t.Helper()
	n.do(func() error {
		return filepath.WalkDir(n.from, func(p string, d os.DirEntry, err error) error {
			rel, _ := filepath.Rel(n.from, p)
			if err != nil || d.IsDir() {
				return err
			}
			for _, e := range except {
				if rel == e {
					return nil
				}
			}
			data, err := os.ReadFile(p)
			if err == nil {
				n.write(filepath.Join("pki", rel), string(data))
			}
			return err
		})
	})
}

func (n *twoNodes) revoke(name string) {
	n.t.Helper()
	n.do(func() error { return n.main.Revoke(context.Background(), name) })
}

func (n *twoNodes) look() { n.s.syncClientFiles(context.Background()) }

func (n *twoNodes) killed(want ...string) {
	n.t.Helper()
	if fmt.Sprint(n.fm.killed) != fmt.Sprint(want) {
		n.t.Errorf("disconnected %v, want %v", n.fm.killed, want)
	}
}

func TestClientFilesRevokedElsewhere(t *testing.T) {
	n := newTwoNodes(t, config.Agent{})
	n.look()
	n.killed()

	// The index arrives first: OpenVPN would let alice in again, so wait.
	n.revoke("alice")
	n.copyPKI("crl.pem", "crl.der")
	n.look()
	n.killed()
	n.copyPKI()
	n.look()
	n.killed("alice")
	if n.read("crl.pem") != n.read("pki/crl.pem") {
		t.Error("the new CRL is not where OpenVPN reads it")
	}
	n.look()
	n.killed("alice") // once

	// OpenVPN not reachable: tried again.
	n.revoke("bob")
	n.copyPKI()
	n.fm.down = true
	n.look()
	n.fm.down, n.fm.killed = false, nil
	n.look()
	n.killed("bob")

	// A new client is there without a restart; unrevoked and revoked again counts.
	n.do(func() error { return n.main.Unrevoke(context.Background(), "bob") })
	n.copyPKI()
	n.look()
	if n.read("crl.pem") != n.read("pki/crl.pem") {
		t.Error("the CRL without bob was not copied")
	}
	n.revoke("bob")
	n.copyPKI()
	n.fm.killed = nil
	n.look()
	n.killed("bob")
}

// Revoked clients the agent finds at its start are only taken note of, and
// one revoked in trapdoor is disconnected by that request alone.
func TestClientFilesKnownRevocations(t *testing.T) {
	n := newTwoNodes(t, config.Agent{})
	n.revoke("alice")
	n.copyPKI()
	n.s.files = clientFiles{} // the agent was restarted
	n.look()
	n.look()
	n.killed()

	n.s.filesMu.Lock()
	n.do(func() error { return n.s.PKI().Revoke(context.Background(), "carol") })
	n.s.revokedHere(context.Background(), "carol")
	n.s.filesMu.Unlock()
	n.look()
	n.killed()
}

func TestClientFilesCRLLeftAlone(t *testing.T) {
	n := newTwoNodes(t, config.Agent{})
	other := filepath.Join(t.TempDir(), "pki")
	if _, err := pki.Init(other, pki.InitOptions{CommonName: "Company CA"}, pki.Options{}); err != nil {
		t.Fatal(err)
	}
	company, err := os.ReadFile(filepath.Join(other, "crl.pem"))
	if err != nil {
		t.Fatal(err)
	}
	own := n.read("crl.pem")
	n.revoke("alice")
	n.copyPKI()
	newer := n.read("pki/crl.pem")
	for name, file := range map[string]string{
		"a company CA's CRL": string(company),
		"a bundle":           own + string(company),
		"not a CRL":          "nonsense\n",
	} {
		n.write("crl.pem", file)
		n.look()
		if n.read("crl.pem") != file {
			t.Errorf("%s was replaced", name)
		}
	}

	// A half written or foreign CRL in the PKI is not passed on.
	for _, bad := range []string{newer[:len(newer)/2], string(company), ""} {
		n.write("crl.pem", own)
		n.write("pki/crl.pem", bad)
		n.look()
		if n.read("crl.pem") != own {
			t.Errorf("a bad CRL was copied: %.40q", bad)
		}
	}

	// The newer one was copied next to server.conf first: no step back.
	n.write("crl.pem", newer)
	n.write("pki/crl.pem", own)
	n.look()
	if n.read("crl.pem") != newer {
		t.Error("the CRL that revokes alice was replaced by the older one")
	}

	// A missing one is made.
	n.do(func() error { return os.Remove(filepath.Join(n.dir, "crl.pem")) })
	n.write("pki/crl.pem", newer)
	n.look()
	if n.read("crl.pem") != newer {
		t.Error("the missing CRL was not made")
	}
}

// An older CRL that revokes somebody the one in use does not is still used.
func TestClientFilesOlderCRLRevokesMore(t *testing.T) {
	n := newTwoNodes(t, config.Agent{})
	n.revoke("alice")
	later, err := pki.Open(filepath.Join(n.dir, "pki"), pki.Options{
		CRLCopies: n.s.cfg.CRLCopies, Now: func() time.Time { return time.Now().Add(time.Hour) }})
	if err != nil {
		t.Fatal(err)
	}
	n.do(func() error { return later.GenCRL(context.Background()) }) // newer, without alice
	n.copyPKI()
	n.look()
	if n.read("crl.pem") != n.read("pki/crl.pem") {
		t.Error("alice's revocation is not in use")
	}
	n.killed("alice")
}

func TestClientFilesAddresses(t *testing.T) {
	n := newTwoNodes(t, config.Agent{Firewall: FirewallFile})
	const rules = "trapdoor-firewall.rules"
	n.write("ccd/alice", "ifconfig-push 10.9.0.12 255.255.255.0\n")
	n.look()
	n.look()
	if _, err := os.Stat(filepath.Join(n.dir, rules)); err == nil {
		t.Fatal("rules written although none were saved")
	}

	p := `{"enabled":true,"default":"deny","rules":[{"client":"alice","to":"192.168.1.0/24","action":"allow"}]}`
	n.write("trapdoor-firewall.json", p)
	pol, saved, err := n.s.loadPolicy()
	if err != nil || !saved || len(pol.Rules) != 1 {
		t.Fatalf("policy: %+v, %v, %v", pol, saved, err)
	}
	n.s.refreshFirewall(context.Background())
	if !strings.Contains(n.read(rules), "-s 10.9.0.12/32") {
		t.Fatalf("rules:\n%s", n.read(rules))
	}
	before := n.read(rules)
	n.look()
	n.look()

	// A file that is being copied: one look sees no address.
	n.write("ccd/alice", "")
	n.look()
	n.write("ccd/alice", "ifconfig-push 10.9.0.13 255.255.255.0\n")
	n.look()
	if n.read(rules) != before {
		t.Error("rules changed while the files were still changing")
	}
	n.look()
	if !strings.Contains(n.read(rules), "-s 10.9.0.13/32") {
		t.Errorf("rules not renewed:\n%s", n.read(rules))
	}
	// Changed while the agent was not running.
	n.s.files = clientFiles{}
	n.write("ccd/alice", "ifconfig-push 10.9.0.14 255.255.255.0\n")
	n.look()
	n.look()
	if !strings.Contains(n.read(rules), "-s 10.9.0.14/32") {
		t.Errorf("rules not renewed after the agent's restart:\n%s", n.read(rules))
	}
	if c := strings.Count(n.log.String(), "renewing the access rules"); c != 2 {
		t.Errorf("rules renewed %d times, want 2", c)
	}
}

// The PKI and the ccd files are read for every request: a copy from another
// node shows without restarting the agent (docs/guide.md promises it).
func TestClientFilesReadEachTime(t *testing.T) {
	n := newTwoNodes(t, config.Agent{})
	ctx := context.Background()
	if _, err := n.s.PKI().Get(ctx, "dave"); err == nil {
		t.Fatal("dave is there already")
	}
	n.do(func() error { _, err := n.main.Issue(ctx, pki.IssueRequest{Name: "dave"}); return err })
	n.revoke("carol")
	n.copyPKI()
	n.write("ccd/dave", "ifconfig-push 10.9.0.20 255.255.255.0\n")
	got := map[string]string{}
	list, err := n.s.PKI().List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range list {
		got[c.Name] = string(c.Status) + " " + string(c.Kind)
	}
	if got["dave"] != "valid client" || got["carol"] != "revoked client" {
		t.Errorf("list: %v", got)
	}
	if ips, err := n.s.staticIPs(); err != nil || ips["dave"].String() != "10.9.0.20" {
		t.Errorf("addresses: %v, %v", ips, err)
	}
}
