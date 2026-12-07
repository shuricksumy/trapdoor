package serverconf

import (
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// CRL is one certificate revocation list in a file that "crl-verify"
// points to. When its NextUpdate passes, OpenVPN rejects every client, not
// only the revoked ones. A file can hold several CRLs (a bundle, e.g. a
// company CA's chain); each one is listed.
type CRL struct {
	Path       string // as written in server.conf
	File       string // resolved against the config directory
	Issuer     string // the issuer's common name (or full name)
	ThisUpdate time.Time
	NextUpdate time.Time
	List       *x509.RevocationList // e.g. to check whose CRL it is
	Err        error                // unreadable or not a CRL
}

// CRLFiles lists the files of the "crl-verify" lines. "crl-verify <dir> dir"
// (a directory of revoked serial numbers) has no end date and is left out,
// as are inline CRLs.
func CRLFiles(raw, dir string) (paths, files []string) {
	for _, l := range parseLines(raw) {
		if l.name != "crl-verify" || len(l.args) == 0 || l.args[0] == "[inline]" {
			continue
		}
		if len(l.args) > 1 && l.args[1] == "dir" {
			continue
		}
		p := strings.Trim(l.args[0], `"`)
		f := p
		if !filepath.IsAbs(f) {
			f = filepath.Join(dir, f)
		}
		paths, files = append(paths, p), append(files, f)
	}
	return paths, files
}

// CRLs reads every CRL that server.conf's "crl-verify" lines point to.
// A file that cannot be read or parsed gives one entry with Err set.
func CRLs(raw, dir string) []CRL {
	paths, files := CRLFiles(raw, dir)
	var out []CRL
	for i, f := range files {
		lists, err := ReadCRLFile(f)
		if err != nil {
			out = append(out, CRL{Path: paths[i], File: f, Err: err})
			continue
		}
		for _, l := range lists {
			out = append(out, CRL{Path: paths[i], File: f, Issuer: issuerName(l), ThisUpdate: l.ThisUpdate.UTC(), NextUpdate: l.NextUpdate.UTC(), List: l})
		}
	}
	return out
}

// ReadCRLFile parses a CRL file: one or more PEM "X509 CRL" blocks, or a
// single DER CRL (as OpenVPN accepts both).
func ReadCRLFile(file string) ([]*x509.RevocationList, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	var out []*x509.RevocationList
	rest, sawPEM := data, false
	for {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			break
		}
		sawPEM = true
		if block.Type != "X509 CRL" {
			continue
		}
		l, err := parseCRL(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", filepath.Base(file), err)
		}
		out = append(out, l)
	}
	if !sawPEM {
		l, err := parseCRL(data)
		if err != nil {
			return nil, fmt.Errorf("%s is not a CRL (PEM or DER): %w", filepath.Base(file), err)
		}
		out = append(out, l)
	}
	if len(out) == 0 {
		return nil, errors.New(filepath.Base(file) + " has no X509 CRL block")
	}
	return out, nil
}

func issuerName(l *x509.RevocationList) string {
	if l.Issuer.CommonName != "" {
		return l.Issuer.CommonName
	}
	return l.Issuer.String()
}
