package serverconf

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// testCRL makes a CA named cn and a CRL it signed that ends at next (DER).
func testCRL(t *testing.T, cn string, next time.Time) []byte {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: cn},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		SubjectKeyId: []byte{1, 2, 3},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	ca, _ := x509.ParseCertificate(der)
	crl, err := x509.CreateRevocationList(rand.Reader, &x509.RevocationList{
		Number: big.NewInt(1), ThisUpdate: next.Add(-48 * time.Hour), NextUpdate: next,
	}, ca, key)
	if err != nil {
		t.Fatal(err)
	}
	return crl
}

func pemCRL(der []byte) []byte { return pem.EncodeToMemory(&pem.Block{Type: "X509 CRL", Bytes: der}) }

func TestCRLs(t *testing.T) {
	dir := t.TempDir()
	soon := time.Now().Add(10 * 24 * time.Hour).Truncate(time.Second).UTC()
	later := time.Now().Add(300 * 24 * time.Hour).Truncate(time.Second).UTC()
	write := func(name string, data []byte) {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("crl.pem", pemCRL(testCRL(t, "Own CA", later)))
	// A company CA's bundle: root and issuing CA, PEM, with a comment line.
	write("bundle.pem", append(append([]byte("# root\n"), pemCRL(testCRL(t, "Root CA", later))...), pemCRL(testCRL(t, "Issuing CA", soon))...))
	write("crl.der", testCRL(t, "DER CA", soon))
	write("junk.pem", []byte("not a crl\n"))

	raw := "crl-verify crl.pem\ncrl-verify " + filepath.Join(dir, "bundle.pem") + "\ncrl-verify crl.der\n" +
		"crl-verify junk.pem\ncrl-verify missing.pem\ncrl-verify revoked dir\n"
	got := CRLs(raw, dir)
	if len(got) != 6 {
		t.Fatalf("got %d entries: %+v", len(got), got)
	}
	want := []struct {
		path, issuer string
		next         time.Time
		bad          bool
	}{
		{"crl.pem", "Own CA", later, false},
		{filepath.Join(dir, "bundle.pem"), "Root CA", later, false},
		{filepath.Join(dir, "bundle.pem"), "Issuing CA", soon, false},
		{"crl.der", "DER CA", soon, false},
		{"junk.pem", "", time.Time{}, true},
		{"missing.pem", "", time.Time{}, true},
	}
	for i, w := range want {
		g := got[i]
		if g.Path != w.path || g.Issuer != w.issuer || !g.NextUpdate.Equal(w.next) || (g.Err != nil) != w.bad {
			t.Errorf("%d: got %+v, want %+v", i, g, w)
		}
	}
}

func TestCheckCRL(t *testing.T) {
	dir := t.TempDir()
	for _, f := range []string{"ca.crt", "server.crt", "server.key", "tls-crypt-v2.key"} {
		_ = os.WriteFile(filepath.Join(dir, f), []byte("x"), 0o600)
	}
	_ = os.Mkdir(filepath.Join(dir, "ccd"), 0o755)
	crlWarning := func() string {
		for _, p := range Check(context.Background(), sample, dir, "") {
			if strings.HasPrefix(p.Message, "crl-verify:") {
				return p.Message
			}
		}
		return ""
	}
	_ = os.WriteFile(filepath.Join(dir, "crl.pem"), pemCRL(testCRL(t, "Old CA", time.Now().Add(-24*time.Hour))), 0o644)
	if w := crlWarning(); !strings.Contains(w, "Old CA") || !strings.Contains(w, "expired") {
		t.Errorf("expired CRL: %q", w)
	}
	_ = os.WriteFile(filepath.Join(dir, "crl.pem"), pemCRL(testCRL(t, "Old CA", time.Now().Add(24*time.Hour))), 0o644)
	if w := crlWarning(); w != "" {
		t.Errorf("valid CRL warned: %q", w)
	}
	_ = os.WriteFile(filepath.Join(dir, "crl.pem"), []byte("garbage"), 0o644)
	if w := crlWarning(); !strings.Contains(w, "not a CRL") {
		t.Errorf("garbage CRL: %q", w)
	}
}

// A version 1 CRL, as "openssl ca -gencrl" writes without a crlnumber file:
// its end date is read and its signature checks against the CA.
func TestCRLVersion1(t *testing.T) {
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Old CA"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true}
	der, _ := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	ca, _ := x509.ParseCertificate(der)
	next := time.Now().Add(30 * 24 * time.Hour).UTC().Truncate(time.Second)
	alg := pkix.AlgorithmIdentifier{Algorithm: asn1.ObjectIdentifier{1, 2, 840, 10045, 4, 3, 2}}
	type revoked struct {
		Serial *big.Int
		When   time.Time
	}
	for _, withRevoked := range []bool{false, true} {
		tbs := struct {
			Algorithm  pkix.AlgorithmIdentifier
			Issuer     asn1.RawValue
			ThisUpdate time.Time
			NextUpdate time.Time
			Revoked    []revoked `asn1:"optional"`
		}{alg, asn1.RawValue{FullBytes: ca.RawSubject}, time.Now().UTC().Truncate(time.Second), next, nil}
		if withRevoked {
			tbs.Revoked = []revoked{{big.NewInt(7), time.Now().UTC().Truncate(time.Second)}}
		}
		tbsDER, err := asn1.Marshal(tbs)
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(tbsDER)
		sig, _ := ecdsa.SignASN1(rand.Reader, key, sum[:])
		crl, err := asn1.Marshal(struct {
			TBS       asn1.RawValue
			Algorithm pkix.AlgorithmIdentifier
			Signature asn1.BitString
		}{asn1.RawValue{FullBytes: tbsDER}, alg, asn1.BitString{Bytes: sig, BitLength: 8 * len(sig)}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := x509.ParseRevocationList(crl); err == nil {
			t.Fatal("Go reads version 1 CRLs now: the fallback can go")
		}
		dir := t.TempDir()
		_ = os.WriteFile(filepath.Join(dir, "crl.pem"), pemCRL(crl), 0o644)
		got := CRLs("crl-verify crl.pem\n", dir)
		if len(got) != 1 || got[0].Err != nil || got[0].Issuer != "Old CA" || !got[0].NextUpdate.Equal(next) {
			t.Fatalf("revoked=%v: %+v", withRevoked, got)
		}
		if err := got[0].List.CheckSignatureFrom(ca); err != nil {
			t.Errorf("revoked=%v: signature: %v", withRevoked, err)
		}
	}
}
