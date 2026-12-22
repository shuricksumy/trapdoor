package pki

import (
	"crypto/x509"
	"encoding/pem"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// Lines as easyrsa 3.2's vars.example has them, plus what people write.
const sampleVars = `# Easy-RSA 3 parameter settings
if [ -z "$EASYRSA_CALLER" ]; then
	echo "You appear to be sourcing an Easy-RSA *vars* file." >&2
	return 1
fi
#set_var EASYRSA_DN	"cn_only"
set_var EASYRSA_DN	"org"
set_var EASYRSA_REQ_COUNTRY	"US"
set_var EASYRSA_REQ_PROVINCE	'California'
set_var EASYRSA_REQ_CITY	San_Francisco # a comment
set_var EASYRSA_REQ_ORG	"Copyleft Certificate Co"
set_var EASYRSA_REQ_EMAIL	"me@example.net"
set_var EASYRSA_REQ_OU		"My Organizational Unit"
set_var EASYRSA_CA_EXPIRE	7300
set_var EASYRSA_CERT_EXPIRE	"3650"
set_var EASYRSA_CERT_EXPIRE	10
set_var EASYRSA_CRL_DAYS	$DAYS
set_var EASYRSA_ALGO		ec
set_var EASYRSA_DIGEST		"sha512"
`

func TestParseVars(t *testing.T) {
	v, problems, unused := ParseVars([]byte(sampleVars))
	want := Vars{CADays: 7300, CertDays: 3650, DN: DNOrg, Country: "US", Province: "California", City: "San_Francisco",
		Org: "Copyleft Certificate Co", OU: "My Organizational Unit", Email: "me@example.net"}
	if v != want {
		t.Errorf("vars = %+v\nwant   %+v", v, want)
	}
	// $DAYS is shell, not a value; the second CERT_EXPIRE loses (easyrsa: first set_var wins)
	if len(problems) != 1 || !strings.HasPrefix(problems[0], "EASYRSA_CRL_DAYS") {
		t.Errorf("problems = %v", problems)
	}
	if !slices.Equal(unused, []string{"EASYRSA_ALGO", "EASYRSA_DIGEST"}) {
		t.Errorf("unused = %v", unused)
	}
}

func TestParseVarsHostile(t *testing.T) {
	for _, line := range []string{
		"set_var EASYRSA_REQ_ORG \"$(rm -rf /)\"",
		"set_var EASYRSA_REQ_ORG `id`",
		"set_var EASYRSA_REQ_ORG \"a\\\"b\"",
		"set_var EASYRSA_REQ_ORG \"evil/CN=admin\"",
		"set_var EASYRSA_REQ_ORG \"unclosed",
		"set_var EASYRSA_REQ_ORG a; id",
		"set_var EASYRSA_CERT_EXPIRE 99999",
		"set_var EASYRSA_CRL_DAYS 7",
		"set_var EASYRSA_REQ_COUNTRY USA",
		"set_var EASYRSA_DN everything",
		"set_var EASYRSA_REQ_EMAIL nobody",
	} {
		v, problems, _ := ParseVars([]byte(line + "\n"))
		if v != (Vars{}) || len(problems) != 1 {
			t.Errorf("%s: vars %+v, problems %v", line, v, problems)
		}
	}
}

func TestUpdateVars(t *testing.T) {
	v, _, _ := ParseVars([]byte(sampleVars))
	v.CertDays, v.Org, v.OU, v.CRLDays = 400, "Example Ltd", "", 180
	out, err := UpdateVars([]byte(sampleVars), v)
	if err != nil {
		t.Fatal(err)
	}
	got := string(out)
	for _, want := range []string{
		"return 1\nfi\n#set_var EASYRSA_DN\t\"cn_only\"\n", // other lines kept in place
		"set_var EASYRSA_CERT_EXPIRE  \"400\"\nset_var EASYRSA_CERT_EXPIRE\t10\n",
		"set_var EASYRSA_REQ_ORG      \"Example Ltd\"\n",
		"set_var EASYRSA_ALGO\t\tec\n",
		"set_var EASYRSA_CERT_EXPIRE\t10\nset_var EASYRSA_CRL_DAYS     \"180\"\n", // the unusable line is replaced
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
	if strings.Contains(got, "EASYRSA_REQ_OU") {
		t.Errorf("OU not removed:\n%s", got)
	}
	// what was written reads back the same
	if back, problems, _ := ParseVars(out); back != v || len(problems) != 0 {
		t.Errorf("read back %+v %v, want %+v", back, problems, v)
	}
	if _, err := UpdateVars(nil, Vars{Org: `x"; id; "`}); err == nil {
		t.Error("unsafe value written")
	}
	// appended under a header when the file lacks the key
	if out, _ := UpdateVars([]byte("# mine\n"), Vars{CRLDays: 90}); string(out) != "# mine\n\n# Certificate settings, written by trapdoor (also read by easyrsa)\nset_var EASYRSA_CRL_DAYS     \"90\"\n" {
		t.Errorf("appended: %q", out)
	}
	// appended again later: still one header, the new key under it
	first, _ := UpdateVars(nil, Vars{CRLDays: 90})
	second, _ := UpdateVars(first, Vars{CRLDays: 90, Org: "Example"})
	if want := "# Certificate settings, written by trapdoor (also read by easyrsa)\nset_var EASYRSA_CRL_DAYS     \"90\"\nset_var EASYRSA_REQ_ORG      \"Example\"\n"; string(second) != want {
		t.Errorf("second save:\n%s", second)
	}
	if out, _ := UpdateVars(nil, Vars{}); out != nil {
		t.Errorf("empty vars wrote %q", out)
	}
}

func TestStoreUsesVars(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "pki")
	c := newClock()
	vars := Vars{CADays: 365, CertDays: 400, CRLDays: 60, DN: DNOrg, Country: "us", Org: "Example Ltd", Email: "pki@example.com"}
	if err := WriteVars(dir, vars); err != nil {
		t.Fatal(err)
	}
	s, err := Init(dir, InitOptions{CommonName: "Example CA"}, Options{Now: c.Now})
	if err != nil {
		t.Fatal(err)
	}
	ca := readCertFile(t, filepath.Join(dir, "ca.crt"))
	if got := ca.NotAfter.Sub(ca.NotBefore); got != 365*24*time.Hour {
		t.Errorf("CA lifetime = %v", got)
	}
	if ca.Subject.String() != "CN=Example CA,O=Example Ltd,C=US,1.2.840.113549.1.9.1=pki@example.com" {
		t.Errorf("CA subject = %s", ca.Subject)
	}

	// 400 days would outlive the 365-day CA: it ends with the CA
	if _, err := s.Issue(ctx(), IssueRequest{Name: "alice"}); err != nil {
		t.Fatal(err)
	}
	alice := readCertFile(t, filepath.Join(dir, "issued", "alice.crt"))
	if !alice.NotAfter.Equal(ca.NotAfter) {
		t.Errorf("alice ends %v, CA %v", alice.NotAfter, ca.NotAfter)
	}
	if alice.Subject.CommonName != "alice" || alice.Subject.Organization[0] != "Example Ltd" {
		t.Errorf("alice subject = %s", alice.Subject)
	}
	idx := string(mustRead(t, filepath.Join(dir, "index.txt")))
	if !strings.Contains(idx, "\t/C=US/O=Example Ltd/CN=alice/emailAddress=pki@example.com\n") {
		t.Errorf("index.txt:\n%s", idx)
	}
	if got, err := s.Get(ctx(), "alice"); err != nil || got.Name != "alice" {
		t.Errorf("Get(alice) = %+v, %v", got, err)
	}
	crl := readCRL(t, filepath.Join(dir, "crl.pem"))
	if got := crl.NextUpdate.Sub(crl.ThisUpdate); got != 60*24*time.Hour {
		t.Errorf("CRL lifetime = %v", got)
	}

	// changed vars apply to the next certificate, without reopening
	vars.CertDays, vars.DN = 30, DNCNOnly
	if err := WriteVars(dir, vars); err != nil {
		t.Fatal(err)
	}
	if !fileExists(filepath.Join(dir, "vars.bak")) {
		t.Error("no vars.bak")
	}
	if _, err := s.Issue(ctx(), IssueRequest{Name: "bob"}); err != nil {
		t.Fatal(err)
	}
	bob := readCertFile(t, filepath.Join(dir, "issued", "bob.crt"))
	if got := bob.NotAfter.Sub(bob.NotBefore); got != 30*24*time.Hour || bob.Subject.String() != "CN=bob" {
		t.Errorf("bob: %v %s", got, bob.Subject)
	}
	// Options still win over vars
	s2, err := Open(dir, Options{Now: c.Now, CertValidity: 10 * 24 * time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	if cert, crlV := s2.Validity(); cert != 10*24*time.Hour || crlV != 60*24*time.Hour {
		t.Errorf("validity = %v %v", cert, crlV)
	}
}

func readCertFile(t *testing.T, path string) *x509.Certificate {
	t.Helper()
	block, _ := pem.Decode(mustRead(t, path))
	c, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func readCRL(t *testing.T, path string) *x509.RevocationList {
	t.Helper()
	block, _ := pem.Decode(mustRead(t, path))
	c, err := x509.ParseRevocationList(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	return c
}
