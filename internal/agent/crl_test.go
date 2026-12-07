package agent

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/shuricksumy/trapdoor/internal/config"
	"github.com/shuricksumy/trapdoor/internal/pki"
	"github.com/shuricksumy/trapdoor/internal/serverconf"
)

// The info lists every CRL of crl-verify, telling trapdoor's own from a
// company CA's; the own one is renewed before it ends (a CRL taken over
// from easyrsa lasts 180 days).
func TestCRLs(t *testing.T) {
	dir := t.TempDir()
	copyFile := filepath.Join(dir, "crl.pem")
	p, err := pki.Init(filepath.Join(dir, "pki"), pki.InitOptions{CommonName: "Own CA"},
		pki.Options{CRLValidity: 180 * 24 * time.Hour, CRLCopies: []string{copyFile}})
	if err != nil {
		t.Fatal(err)
	}
	// Another CA's CRL, as a company CA would publish it.
	otherDir := filepath.Join(t.TempDir(), "pki")
	if _, err := pki.Init(otherDir, pki.InitOptions{CommonName: "Company CA"}, pki.Options{}); err != nil {
		t.Fatal(err)
	}
	ext, err := os.ReadFile(filepath.Join(otherDir, "crl.pem"))
	if err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(dir, "company.pem"), ext, 0o644)
	conf := "server 10.8.0.0 255.255.255.0\ncrl-verify crl.pem\ncrl-verify company.pem\ncrl-verify gone.pem\n"
	if err := os.WriteFile(filepath.Join(dir, "server.conf"), []byte(conf), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := config.Agent{Token: "secret", OpenVPNDir: dir, PKIDir: filepath.Join(dir, "pki"), MgmtAddr: "127.0.0.1:1"}
	s := New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), p)
	ctx := context.Background()

	crls := s.Info(ctx).CRLs
	if len(crls) != 3 {
		t.Fatalf("crls: %+v", crls)
	}
	if c := crls[0]; c.Path != "crl.pem" || c.Issuer != "Own CA" || !c.Own || c.Error != "" ||
		c.NextUpdate.Sub(time.Now()) < 179*24*time.Hour {
		t.Errorf("own CRL: %+v", c)
	}
	if c := crls[1]; c.Path != "company.pem" || c.Issuer != "Company CA" || c.Own || c.NextUpdate.IsZero() {
		t.Errorf("company CRL: %+v", c)
	}
	if c := crls[2]; c.Path != "gone.pem" || c.Error == "" {
		t.Errorf("missing CRL: %+v", c)
	}

	// Far from its end: left alone.
	before := crlNumber(t, copyFile)
	s.renewCRL(ctx, time.Now())
	if crlNumber(t, copyFile) != before {
		t.Error("CRL renewed although it lasts another 180 days")
	}
	// 20 days before its end: renewed, the copy next to server.conf too.
	s.renewCRL(ctx, time.Now().Add(160*24*time.Hour))
	if crlNumber(t, copyFile) <= before || crlNumber(t, filepath.Join(dir, "pki", "crl.pem")) <= before {
		t.Error("CRL not renewed 20 days before its end")
	}
	// The company CRL is never touched.
	if got, _ := os.ReadFile(filepath.Join(dir, "company.pem")); string(got) != string(ext) {
		t.Error("company CRL changed")
	}
}

func crlNumber(t *testing.T, file string) int64 {
	t.Helper()
	lists, err := serverconf.ReadCRLFile(file)
	if err != nil {
		t.Fatal(err)
	}
	return lists[0].Number.Int64()
}
