package agent

import (
	"context"
	"crypto/x509"
	"encoding/pem"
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

func TestPKISettings(t *testing.T) {
	dir := t.TempDir()
	pkiDir := filepath.Join(dir, "pki")
	cfg := config.Agent{Token: "secret", OpenVPNDir: dir, PKIDir: pkiDir, CRLCopies: []string{"-"}}
	s := New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), nil)
	s.mgmt = &fakeMgmt{}
	srv := httptest.NewServer(serve(s))
	t.Cleanup(srv.Close)
	c := NewClient(srv.URL, "secret", 10*time.Second).Server(DefaultServerID)
	ctx := context.Background()

	// no PKI, no vars: the defaults
	info, err := c.PKISettings(ctx)
	if err != nil || info.HasCA || info.Exists || info.Settings != pkiDefaults() || info.InFile != (api.PKISettings{}) {
		t.Fatalf("empty: %+v, %v", info, err)
	}
	if _, err := c.SetPKISettings(ctx, api.PKISettings{CertDays: 100}); !IsStatus(err, http.StatusConflict) {
		t.Errorf("without a CA: %v", err)
	}

	// a vars file from easyrsa / openvpn-ui is read as it is
	if err := os.MkdirAll(pkiDir, 0o700); err != nil {
		t.Fatal(err)
	}
	vars := "set_var EASYRSA_CA_EXPIRE 1000\nset_var EASYRSA_CRL_DAYS $X\nset_var EASYRSA_ALGO ec\n"
	if err := os.WriteFile(filepath.Join(pkiDir, "vars"), []byte(vars), 0o644); err != nil {
		t.Fatal(err)
	}
	store, err := pki.Init(pkiDir, pki.InitOptions{}, pki.Options{})
	if err != nil {
		t.Fatal(err)
	}
	s.setPKI(store)
	info, err = c.PKISettings(ctx)
	if err != nil || !info.HasCA || info.CAEnd == nil || info.Settings.CADays != 1000 || info.InFile.CADays != 1000 ||
		info.Settings.CertDays != 825 || len(info.Problems) != 1 || len(info.Unused) != 1 {
		t.Fatalf("with vars: %+v, %v", info, err)
	}
	if got := info.CAEnd.Sub(time.Now()).Hours() / 24; got < 998 || got > 1001 {
		t.Errorf("CA ends in %.0f days", got)
	}

	// saved: new certificates and the CRL follow; the CA lifetime stays
	info, err = c.SetPKISettings(ctx, api.PKISettings{CADays: 5, CertDays: 400, CRLDays: 90, DN: "org", Country: "DE", Org: "Example GmbH"})
	if err != nil || info.InFile.CADays != 1000 || info.InFile.CertDays != 400 || info.Settings.CRLDays != 90 {
		t.Fatalf("saved: %+v, %v", info, err)
	}
	data, _ := os.ReadFile(filepath.Join(pkiDir, "vars"))
	if !strings.Contains(string(data), "set_var EASYRSA_ALGO ec\n") || !strings.Contains(string(data), `set_var EASYRSA_REQ_ORG      "Example GmbH"`) {
		t.Errorf("vars:\n%s", data)
	}
	crl := pemBlock(t, filepath.Join(pkiDir, "crl.pem"))
	if l, err := x509.ParseRevocationList(crl); err != nil || l.NextUpdate.Sub(l.ThisUpdate) != 90*24*time.Hour {
		t.Errorf("CRL not renewed with 90 days: %v", err)
	}
	if _, err := c.IssueCert(ctx, api.IssueCertRequest{Name: "alice"}); err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(pemBlock(t, filepath.Join(pkiDir, "issued", "alice.crt")))
	if err != nil || cert.Subject.String() != "CN=alice,O=Example GmbH,C=DE" || cert.NotAfter.Sub(cert.NotBefore) != 400*24*time.Hour {
		t.Errorf("alice: %v %s %v", err, cert.Subject, cert.NotAfter.Sub(cert.NotBefore))
	}

	for _, bad := range []api.PKISettings{{CRLDays: 10}, {CertDays: 5000}, {Country: "Germany"}, {Org: `a"b`}, {DN: "x"}} {
		if _, err := c.SetPKISettings(ctx, bad); !IsStatus(err, http.StatusBadRequest) {
			t.Errorf("%+v: %v", bad, err)
		}
	}
}

func TestCheckSetupPKI(t *testing.T) {
	s := New(config.Agent{Token: "x", PKIDir: t.TempDir()}, slog.New(slog.NewTextHandler(io.Discard, nil)), nil)
	ok := []api.SetupRequest{
		{},
		{PKI: &api.PKISettings{CADays: 7300, CertDays: 825}, ServerCertDays: 3650},
		{PKI: &api.PKISettings{CADays: 365, CertDays: 365}, ServerCertDays: 365},
	}
	for _, r := range ok {
		if err := s.checkSetupPKI(r); err != nil {
			t.Errorf("%+v: %v", r.PKI, err)
		}
	}
	bad := map[string]api.SetupRequest{
		"server certificate": {PKI: &api.PKISettings{CADays: 365}, ServerCertDays: 400},
		"client certificate": {PKI: &api.PKISettings{CADays: 365, CertDays: 400}},
		"CRL":                {PKI: &api.PKISettings{CRLDays: 5}},
		"1 to 3650":          {ServerCertDays: 4000},
	}
	for want, r := range bad {
		if err := s.checkSetupPKI(r); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}
}

func pemBlock(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := pem.Decode(data)
	if b == nil {
		t.Fatalf("%s: no PEM", path)
	}
	return b.Bytes
}
