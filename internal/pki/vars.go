package pki

import (
	"bytes"
	"crypto/x509/pkix"
	"encoding/asn1"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Vars are the certificate settings of easyrsa's "vars" file that the native
// PKI uses. The file is read as data, never run: only plain
// `set_var EASYRSA_X value` lines count. Zero values mean "not set": the
// built-in default applies.
type Vars struct {
	CADays   int    // EASYRSA_CA_EXPIRE: lifetime of a new CA
	CertDays int    // EASYRSA_CERT_EXPIRE: default lifetime of new certificates
	CRLDays  int    // EASYRSA_CRL_DAYS: lifetime of each new crl.pem
	DN       string // EASYRSA_DN: "cn_only" (default) or "org"
	Country  string // EASYRSA_REQ_COUNTRY (org mode)
	Province string // EASYRSA_REQ_PROVINCE
	City     string // EASYRSA_REQ_CITY
	Org      string // EASYRSA_REQ_ORG
	OU       string // EASYRSA_REQ_OU
	Email    string // EASYRSA_REQ_EMAIL
}

// Limits of the values in days.
const (
	MaxCADays   = 30 * 365
	MaxCertDays = 3650
	// The agent renews its CRL 30 days before it ends; a shorter lifetime
	// would have it renewed all the time.
	MinCRLDays = 40
	MaxCRLDays = 3650
)

// DN modes.
const (
	DNCNOnly = "cn_only"
	DNOrg    = "org"
)

// VarsFile is the name of the file in the PKI directory (easyrsa 3.1+ looks
// for it there first).
const VarsFile = "vars"

type varKey struct {
	name string
	num  func(v *Vars) *int
	str  func(v *Vars) *string
}

var varKeys = []varKey{
	{name: "EASYRSA_CA_EXPIRE", num: func(v *Vars) *int { return &v.CADays }},
	{name: "EASYRSA_CERT_EXPIRE", num: func(v *Vars) *int { return &v.CertDays }},
	{name: "EASYRSA_CRL_DAYS", num: func(v *Vars) *int { return &v.CRLDays }},
	{name: "EASYRSA_DN", str: func(v *Vars) *string { return &v.DN }},
	{name: "EASYRSA_REQ_COUNTRY", str: func(v *Vars) *string { return &v.Country }},
	{name: "EASYRSA_REQ_PROVINCE", str: func(v *Vars) *string { return &v.Province }},
	{name: "EASYRSA_REQ_CITY", str: func(v *Vars) *string { return &v.City }},
	{name: "EASYRSA_REQ_ORG", str: func(v *Vars) *string { return &v.Org }},
	{name: "EASYRSA_REQ_OU", str: func(v *Vars) *string { return &v.OU }},
	{name: "EASYRSA_REQ_EMAIL", str: func(v *Vars) *string { return &v.Email }},
}

// VarNames are the vars keys trapdoor uses, in file order.
func VarNames() []string {
	out := make([]string, len(varKeys))
	for i, k := range varKeys {
		out[i] = k.name
	}
	return out
}

var countryRe = regexp.MustCompile(`^[A-Za-z]{2}$`)

var setVarRe = regexp.MustCompile(`^\s*set_var\s+([A-Za-z_][A-Za-z0-9_]*)(?:\s+(.*?))?\s*$`)

// splitValue returns the literal value of a set_var line, or ok=false when it
// is not a plain literal (shell expansion, unbalanced quotes).
func splitValue(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", true
	}
	switch raw[0] {
	case '"', '\'':
		end := strings.IndexByte(raw[1:], raw[0])
		if end < 0 {
			return "", false
		}
		val, rest := raw[1:1+end], strings.TrimSpace(raw[2+end:])
		if rest != "" && !strings.HasPrefix(rest, "#") {
			return "", false
		}
		if raw[0] == '"' && strings.ContainsAny(val, "$`\\") {
			return "", false
		}
		return val, true
	}
	if i := strings.Index(raw, " #"); i >= 0 {
		raw = strings.TrimSpace(raw[:i])
	}
	if strings.ContainsAny(raw, "$`\\\"' \t;|&<>()") {
		return "", false
	}
	return raw, true
}

// ParseVars reads the settings from a vars file. As in easyrsa, the first
// set_var of a key wins. problems lists values that were not used (not a
// plain value, out of range); unused lists the EASYRSA_ keys trapdoor does
// not use.
func ParseVars(data []byte) (v Vars, problems, unused []string) {
	seen := map[string]bool{}
	for _, line := range strings.Split(string(data), "\n") {
		m := setVarRe.FindStringSubmatch(strings.TrimRight(line, "\r"))
		if m == nil {
			continue
		}
		name := m[1]
		k, known := lookupKey(name)
		if !known {
			if !seen[name] {
				unused = append(unused, name)
			}
			seen[name] = true
			continue
		}
		if seen[name] {
			continue
		}
		seen[name] = true
		val, ok := splitValue(m[2])
		if !ok {
			problems = append(problems, name+": not a plain value, not used")
			continue
		}
		if err := k.set(&v, val); err != nil {
			problems = append(problems, name+": "+err.Error()+", not used")
		}
	}
	return v, problems, unused
}

func lookupKey(name string) (varKey, bool) {
	for _, k := range varKeys {
		if k.name == name {
			return k, true
		}
	}
	return varKey{}, false
}

func (k varKey) set(v *Vars, val string) error {
	if k.num != nil {
		if val == "" {
			return nil
		}
		n, err := strconv.Atoi(val)
		if err != nil {
			return fmt.Errorf("%q is not a number of days", val)
		}
		probe := Vars{}
		*k.num(&probe) = n
		if err := probe.Validate(); err != nil {
			return err
		}
		*k.num(v) = n
		return nil
	}
	probe := Vars{}
	*k.str(&probe) = val
	if err := probe.Validate(); err != nil {
		return err
	}
	*k.str(v) = val
	return nil
}

// Validate checks the values; zero values are fine (defaults).
func (v Vars) Validate() error {
	days := func(name string, n, lo, hi int) error {
		if n != 0 && (n < lo || n > hi) {
			return fmt.Errorf("%s must be %d to %d days", name, lo, hi)
		}
		return nil
	}
	for _, err := range []error{
		days("the CA lifetime", v.CADays, 1, MaxCADays),
		days("the certificate lifetime", v.CertDays, 1, MaxCertDays),
		days("the CRL lifetime", v.CRLDays, MinCRLDays, MaxCRLDays),
	} {
		if err != nil {
			return err
		}
	}
	if v.DN != "" && v.DN != DNCNOnly && v.DN != DNOrg {
		return fmt.Errorf("the name format must be %s or %s", DNCNOnly, DNOrg)
	}
	if v.Country != "" && !countryRe.MatchString(v.Country) {
		return errors.New("the country must be a two-letter code, e.g. US")
	}
	for _, f := range []struct{ name, val string }{
		{"the state or province", v.Province}, {"the city", v.City}, {"the organization", v.Org},
		{"the organizational unit", v.OU}, {"the email", v.Email},
	} {
		if len(f.val) > 64 {
			return fmt.Errorf("%s is longer than 64 characters", f.name)
		}
		// "/" would break index.txt's subject; the rest keeps the file safe
		// for easyrsa, which runs it with the shell.
		if strings.ContainsAny(f.val, "/\\\"'$`") || strings.ContainsFunc(f.val, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
			return fmt.Errorf("%s must not contain / \\ \" ' $ ` or control characters", f.name)
		}
	}
	if v.Email != "" && !strings.Contains(v.Email, "@") {
		return errors.New("the email must be an address")
	}
	return nil
}

// UpdateVars writes v into a vars file's content: the first set_var line of
// each key trapdoor uses is replaced (or removed when the value is not set),
// later ones and every other line are kept, missing keys are appended.
func UpdateVars(data []byte, v Vars) ([]byte, error) {
	if err := v.Validate(); err != nil {
		return nil, err
	}
	value := func(k varKey) string {
		if k.num != nil {
			if n := *k.num(&v); n != 0 {
				return strconv.Itoa(n)
			}
			return ""
		}
		return *k.str(&v)
	}
	line := func(k varKey, val string) string { return fmt.Sprintf("set_var %-20s %q", k.name, val) }

	var out []string
	done := map[string]bool{}
	lines := strings.Split(string(data), "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	for _, l := range lines {
		m := setVarRe.FindStringSubmatch(strings.TrimRight(l, "\r"))
		if m != nil {
			if k, ok := lookupKey(m[1]); ok && !done[k.name] {
				done[k.name] = true
				if val := value(k); val != "" {
					out = append(out, line(k, val))
				}
				continue
			}
		}
		out = append(out, l)
	}
	const headerLine = "# Certificate settings, written by trapdoor (also read by easyrsa)"
	header := slices.Contains(out, headerLine) // appended to before: no second header
	for _, k := range varKeys {
		if val := value(k); val != "" && !done[k.name] {
			if !header {
				if len(out) > 0 && out[len(out)-1] != "" {
					out = append(out, "")
				}
				out = append(out, headerLine)
				header = true
			}
			out = append(out, line(k, val))
		}
	}
	if len(out) == 0 {
		return nil, nil
	}
	return []byte(strings.Join(out, "\n") + "\n"), nil
}

// ReadVars reads <dir>/vars; a missing file gives empty Vars.
func ReadVars(dir string) (v Vars, exists bool, problems, unused []string, err error) {
	data, err := os.ReadFile(varsPath(dir))
	if errors.Is(err, fs.ErrNotExist) {
		return Vars{}, false, nil, nil, nil
	}
	if err != nil {
		return Vars{}, false, nil, nil, err
	}
	v, problems, unused = ParseVars(data)
	return v, true, problems, unused, nil
}

// WriteVars updates <dir>/vars with v, keeping the previous file as vars.bak.
func WriteVars(dir string, v Vars) error {
	old, err := os.ReadFile(varsPath(dir))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	data, err := UpdateVars(old, v)
	if err != nil {
		return err
	}
	if bytes.Equal(old, data) {
		return nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if old != nil {
		if err := writeFileAtomic(varsPath(dir)+".bak", old, 0o644); err != nil {
			return err
		}
	}
	return writeFileAtomic(varsPath(dir), data, 0o644)
}

func varsPath(dir string) string { return dir + string(os.PathSeparator) + VarsFile }

// days turns a number of days into a duration; 0 stays 0.
func days(n int) time.Duration { return time.Duration(n) * 24 * time.Hour }

var oidEmail = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 9, 1}

// subject is the certificate subject for cn in v's name format, the same
// fields and order as easyrsa (C, ST, L, O, OU, CN, emailAddress), and its
// index.txt form.
func (v Vars) subject(cn string) (pkix.Name, string) {
	n := pkix.Name{CommonName: cn}
	if v.DN != DNOrg {
		return n, "/CN=" + cn
	}
	var idx strings.Builder
	add := func(dst *[]string, key, val string) {
		if val != "" {
			*dst = append(*dst, val)
			idx.WriteString("/" + key + "=" + val)
		}
	}
	add(&n.Country, "C", strings.ToUpper(v.Country))
	add(&n.Province, "ST", v.Province)
	add(&n.Locality, "L", v.City)
	add(&n.Organization, "O", v.Org)
	add(&n.OrganizationalUnit, "OU", v.OU)
	idx.WriteString("/CN=" + cn)
	if v.Email != "" {
		// IA5String, as openssl writes it
		n.ExtraNames = []pkix.AttributeTypeAndValue{{Type: oidEmail, Value: asn1.RawValue{Tag: asn1.TagIA5String, Bytes: []byte(v.Email)}}}
		idx.WriteString("/emailAddress=" + v.Email)
	}
	return n, idx.String()
}
