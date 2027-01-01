package agent

import (
	"bytes"
	"context"
	"crypto/x509"
	"maps"
	"math/big"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/shuricksumy/trapdoor/internal/pki"
	"github.com/shuricksumy/trapdoor/internal/serverconf"
)

// clientFilesEvery is how often the PKI and the ccd files are compared with
// what is in use.
const clientFilesEvery = 20 * time.Second

// clientFiles is what the last look at the files of a server's clients found.
// Every request reads them from disk, so nothing here is needed to list
// clients; it only tells what somebody else changed (a copy from another
// node, easyrsa run by hand).
type clientFiles struct {
	// revoked has the serials of the revoked clients already dealt with; nil
	// before the first look, which only takes note of them.
	revoked map[string]bool
	// rules and ips are from the last look: a change counts once two looks in
	// a row see the same, so files still being copied are left to finish.
	rules string
	ips   map[string]netip.Addr
	// shaped are the addresses the speed limits were last made for.
	shaped map[string]netip.Addr
}

// WatchClientFiles follows changes made outside trapdoor to the PKI and the
// ccd files of the OpenVPN servers.
func (h *Host) WatchClientFiles(ctx context.Context) {
	t := time.NewTicker(clientFilesEvery)
	defer t.Stop()
	for {
		for _, b := range h.list() {
			if s, ok := b.(*Server); ok {
				s.syncClientFiles(ctx)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// syncClientFiles puts a new CRL where OpenVPN reads it, disconnects clients
// it revokes, and renews the access rules and speed limits after fixed
// addresses changed.
func (s *Server) syncClientFiles(ctx context.Context) {
	s.filesMu.Lock()
	defer s.filesMu.Unlock()
	if p := s.PKI(); p != nil {
		if crl := s.ownCRL(filepath.Join(s.cfg.PKIDir, "crl.pem")); crl != nil {
			s.publishCRL(crl)
			s.dropRevoked(ctx, p, crl)
		}
	}
	s.syncAddresses(ctx)
}

// ownCRL reads a file that holds one CRL of trapdoor's CA; nil for anything
// else (missing, half written, a company CA's, a bundle).
func (s *Server) ownCRL(file string) *x509.RevocationList {
	lists, err := serverconf.ReadCRLFile(file)
	if err != nil || len(lists) != 1 {
		return nil
	}
	if ca := s.caCert(); ca == nil || lists[0].CheckSignatureFrom(ca) != nil {
		return nil
	}
	return lists[0]
}

// publishCRL copies the PKI's CRL to where OpenVPN reads it (TD_CRL_COPIES).
// It never replaces a file that is not trapdoor's own CRL, nor one that is
// newer and revokes the same clients (copied there first).
func (s *Server) publishCRL(crl *x509.RevocationList) {
	if !crl.NextUpdate.After(time.Now()) {
		return // it would lock everybody out; renewCRL makes a new one
	}
	data, err := os.ReadFile(filepath.Join(s.cfg.PKIDir, "crl.pem"))
	if err != nil {
		return
	}
	for _, dst := range s.cfg.CRLCopies {
		cur, err := os.ReadFile(dst)
		switch {
		case os.IsNotExist(err):
		case err != nil || bytes.Equal(cur, data):
			continue
		default:
			old := s.ownCRL(dst)
			if old == nil || !newerCRL(crl, old) && !revokesMore(crl, old) {
				continue
			}
		}
		if err := writeAtomic(dst, data, 0o644); err != nil {
			s.log.Warn("could not copy the CRL: OpenVPN still uses the old one", "file", dst, "err", err)
			continue
		}
		s.log.Info("CRL changed outside trapdoor: copied to where OpenVPN reads it", "file", dst, "revoked", len(crl.RevokedCertificateEntries))
	}
}

func newerCRL(a, b *x509.RevocationList) bool {
	if a.Number != nil && b.Number != nil && a.Number.Cmp(b.Number) != 0 {
		return a.Number.Cmp(b.Number) > 0
	}
	return a.ThisUpdate.After(b.ThisUpdate)
}

// revokesMore reports whether a revokes a certificate that b does not.
func revokesMore(a, b *x509.RevocationList) bool {
	in := crlSerials(b)
	for s := range crlSerials(a) {
		if !in[s] {
			return true
		}
	}
	return false
}

func crlSerials(l *x509.RevocationList) map[string]bool {
	out := make(map[string]bool, len(l.RevokedCertificateEntries))
	for _, e := range l.RevokedCertificateEntries {
		out[e.SerialNumber.String()] = true
	}
	return out
}

// dropRevoked disconnects clients that are revoked since the last look.
// Only those in the CRL count: before it arrives OpenVPN would let them in
// again.
func (s *Server) dropRevoked(ctx context.Context, p pki.PKI, crl *x509.RevocationList) {
	certs, err := p.List(ctx)
	if err != nil {
		return
	}
	in := crlSerials(crl)
	now := map[string]bool{}
	for _, c := range certs {
		serial := serialKey(c.Serial)
		if !c.Current || c.Status != pki.StatusRevoked || !in[serial] {
			continue
		}
		if s.files.revoked != nil && !s.files.revoked[serial] {
			n, err := s.mgmt.KillName(ctx, c.Name)
			if err != nil && !s.stopped() {
				continue // OpenVPN is starting: try again at the next look
			}
			s.emergency().endFor(c.Name, "the client was revoked")
			s.log.Info("client revoked outside trapdoor", "name", c.Name, "disconnected", n)
		}
		now[serial] = true
	}
	s.files.revoked = now
}

// serialKey turns index.txt's hexadecimal serial into crlSerials' form.
func serialKey(hex string) string {
	n, ok := new(big.Int).SetString(hex, 16)
	if !ok {
		return ""
	}
	return n.String()
}

// revokedHere takes note of a client revoked through trapdoor (the caller
// disconnects it and holds filesMu).
func (s *Server) revokedHere(ctx context.Context, name string) {
	if s.files.revoked == nil {
		return
	}
	if c, err := s.PKI().Get(ctx, name); err == nil {
		s.files.revoked[serialKey(c.Serial)] = true
	}
}

// syncAddresses renews what is made from the clients' fixed addresses.
func (s *Server) syncAddresses(ctx context.Context) {
	if s.firewallMode() == FirewallOff {
		return
	}
	ips, err := s.staticIPs()
	if err != nil {
		return
	}
	settled := s.files.ips != nil && maps.Equal(ips, s.files.ips)
	s.files.ips = ips
	switch {
	case s.files.shaped == nil:
		s.files.shaped = ips
	case settled && !maps.Equal(ips, s.files.shaped):
		s.files.shaped = ips
		s.shaper().refresh(ctx)
	}

	rules, active, ok := s.rulesNow()
	settled = settled && rules == s.files.rules
	s.files.rules = rules
	if ok && settled && rules != active {
		s.log.Info("the clients' addresses changed outside trapdoor: renewing the access rules")
		s.refreshFirewall(ctx)
	}
}

// rulesNow renders the saved access rules and reads the ones in use; ok is
// false when none were saved or used yet.
func (s *Server) rulesNow() (rules, active string, ok bool) {
	s.fwMu.Lock()
	defer s.fwMu.Unlock()
	p, saved, err := s.loadPolicy()
	if err != nil || !saved {
		return "", "", false
	}
	_, res, err := s.firewallState(p)
	if err != nil || strings.TrimSpace(res.Rules) == "" {
		return "", "", false
	}
	data, err := os.ReadFile(s.firewallTarget().rulesPath)
	if err != nil {
		return "", "", false
	}
	return res.Rules, string(data), true
}
