package pki

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// A member is the PKI of a server that shares its clients with another one
// (a server group). It has the certificates, index.txt and the CRL, but not
// the CA's private key nor the clients' keys: clients are issued and revoked
// on the group's main server, and Replace puts its state here.

// ErrMember: the change must be made on the group's main server.
var ErrMember = errors.New("this server gets its clients from the main server of its group")

// memberFile marks the PKI directory of a member.
const memberFile = "trapdoor-member"

// Snapshot is the state of a PKI that a member needs.
type Snapshot struct {
	CA    []byte `json:"ca"`
	Index []byte `json:"index"`
	CRL   []byte `json:"crl"`
	// Certs are the certificates by serial (PEM), to tell clients from servers.
	Certs map[string][]byte `json:"certs"`
}

// IsMember reports whether the PKI follows another one.
func (s *Store) IsMember() bool { return exists(s.path(memberFile)) }

// Snapshot returns the current state for a member.
func (s *Store) Snapshot(_ context.Context) (Snapshot, error) {
	out := Snapshot{Certs: map[string][]byte{}}
	err := s.withLock(false, func() error {
		for _, f := range []struct {
			name string
			dst  *[]byte
		}{{"ca.crt", &out.CA}, {"index.txt", &out.Index}, {"crl.pem", &out.CRL}} {
			data, err := os.ReadFile(s.path(f.name))
			if err != nil {
				return err
			}
			*f.dst = data
		}
		entries, err := parseIndex(string(out.Index))
		if err != nil {
			return err
		}
		for _, e := range entries {
			for _, p := range []string{
				s.path("certs_by_serial", e.Serial+".pem"),
				s.path("revoked/certs_by_serial", e.Serial+".crt"),
				s.path("issued", e.CN()+".crt"),
			} {
				if c, err := s.readCert(p); err == nil && serialHex(c.SerialNumber) == e.Serial {
					out.Certs[e.Serial] = encodeCert(c.Raw)
					break
				}
			}
		}
		return nil
	})
	return out, err
}

// CreateMember makes dir the PKI of a member and fills it.
func CreateMember(dir string, snap Snapshot, opts Options) (*Store, error) {
	if exists(filepath.Join(dir, "ca.crt")) || exists(filepath.Join(dir, "private/ca.key")) {
		return nil, fmt.Errorf("%w: %s", ErrAlreadyExists, dir)
	}
	s := newStore(dir, opts)
	for _, d := range []string{"private", "issued", "certs_by_serial"} {
		if err := os.MkdirAll(s.path(d), 0o700); err != nil {
			return nil, err
		}
	}
	if err := writeFileAtomic(s.path(memberFile), []byte("Clients come from the main server of the group.\n"), 0o644); err != nil {
		return nil, err
	}
	if err := s.Replace(context.Background(), snap); err != nil {
		return nil, err
	}
	return s, nil
}

// check returns the snapshot's CA, or why it cannot be used.
func (snap Snapshot) check() (*x509.Certificate, []indexEntry, error) {
	ca, err := decodeCert(snap.CA)
	if err != nil {
		return nil, nil, fmt.Errorf("CA certificate: %w", err)
	}
	entries, err := parseIndex(string(snap.Index))
	if err != nil {
		return nil, nil, fmt.Errorf("index.txt: %w", err)
	}
	block, _ := pem.Decode(snap.CRL)
	if block == nil {
		return nil, nil, errors.New("the CRL is not PEM")
	}
	crl, err := x509.ParseRevocationList(block.Bytes)
	if err != nil {
		return nil, nil, fmt.Errorf("CRL: %w", err)
	}
	if err := crl.CheckSignatureFrom(ca); err != nil {
		return nil, nil, fmt.Errorf("the CRL is not from this CA: %w", err)
	}
	for serial, data := range snap.Certs {
		c, err := decodeCert(data)
		if err != nil || serialHex(c.SerialNumber) != serial {
			return nil, nil, fmt.Errorf("certificate %q does not match its serial", serial)
		}
		if err := c.CheckSignatureFrom(ca); err != nil {
			return nil, nil, fmt.Errorf("certificate %s is not from this CA: %w", serial, err)
		}
	}
	return ca, entries, nil
}

// Replace puts the main server's state in place of a member's. The CA must
// stay the same once there is one. The CRL goes first, so a revoked client
// is refused even if the rest fails.
func (s *Store) Replace(_ context.Context, snap Snapshot) error {
	if !s.IsMember() {
		return errors.New("this server has its own certificates and cannot follow another one")
	}
	ca, _, err := snap.check()
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	l, err := lockFile(s.dir, true)
	if err != nil {
		return err
	}
	defer l.unlock()
	if old, err := s.readCert(s.path("ca.crt")); err == nil && !old.Equal(ca) {
		return errors.New("the main server has another CA than this server")
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	for _, dst := range append([]string{s.path("crl.pem")}, s.opts.CRLCopies...) {
		if err := writeFileAtomic(dst, snap.CRL, 0o644); err != nil {
			return err
		}
	}
	if err := writeFileAtomic(s.path("ca.crt"), snap.CA, 0o644); err != nil {
		return err
	}
	for serial, data := range snap.Certs {
		if p := s.path("certs_by_serial", serial+".pem"); !exists(p) {
			if err := writeFileAtomic(p, data, 0o644); err != nil {
				return err
			}
		}
	}
	if err := writeFileAtomic(s.path("index.txt"), snap.Index, 0o644); err != nil {
		return err
	}
	have, err := os.ReadDir(s.path("certs_by_serial"))
	if err != nil {
		return err
	}
	for _, e := range have {
		if serial, ok := strings.CutSuffix(e.Name(), ".pem"); ok && snap.Certs[serial] == nil {
			_ = os.Remove(s.path("certs_by_serial", e.Name()))
		}
	}
	return nil
}

// RemoveMember takes back CreateMember. Files that were in dir before stay.
func RemoveMember(dir string) {
	if !exists(filepath.Join(dir, memberFile)) {
		return
	}
	for _, f := range []string{"ca.crt", "index.txt", "crl.pem", memberFile} {
		_ = os.Remove(filepath.Join(dir, f))
	}
	_ = os.RemoveAll(filepath.Join(dir, "certs_by_serial"))
}
