package agent

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"time"

	"github.com/shuricksumy/trapdoor/internal/api"
	"github.com/shuricksumy/trapdoor/internal/serverconf"
)

// CRLRenewBefore is how long before its end trapdoor renews its own CRL.
// trapdoor's CRLs last ten years, but one taken over from easyrsa
// (openvpn-ui) lasts 180 days, and when it ends OpenVPN rejects every client.
const CRLRenewBefore = 30 * 24 * time.Hour

// crls lists the CRLs of server.conf's crl-verify lines.
func (s *Server) crls() []api.CRLInfo {
	raw, err := os.ReadFile(s.conf.Path)
	if err != nil {
		return nil
	}
	ca := s.caCert()
	var out []api.CRLInfo
	for _, c := range serverconf.CRLs(string(raw), s.cfg.OpenVPNDir) {
		info := api.CRLInfo{Path: c.Path, Issuer: c.Issuer, ThisUpdate: c.ThisUpdate, NextUpdate: c.NextUpdate}
		if c.Err != nil {
			info.Error = c.Err.Error()
		} else if ca != nil && c.List.CheckSignatureFrom(ca) == nil {
			info.Own = true
		}
		out = append(out, info)
	}
	return out
}

// caCert is the PKI's CA certificate, or nil.
func (s *Server) caCert() *x509.Certificate {
	if s.PKI() == nil {
		return nil
	}
	data, err := os.ReadFile(filepath.Join(s.cfg.PKIDir, "ca.crt"))
	if err != nil {
		return nil
	}
	block, _ := pem.Decode(data)
	if block == nil {
		return nil
	}
	c, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil
	}
	return c
}

// renewCRL renews the PKI's CRL (and its copies) when it ends within
// CRLRenewBefore, is missing or cannot be read.
func (s *Server) renewCRL(ctx context.Context, now time.Time) {
	p := s.PKI()
	if _, member := s.member(); p == nil || member {
		return // a member gets its CRL from the main server
	}
	file := filepath.Join(s.cfg.PKIDir, "crl.pem")
	if lists, err := serverconf.ReadCRLFile(file); err == nil && len(lists) > 0 && lists[0].NextUpdate.After(now.Add(CRLRenewBefore)) {
		return
	}
	if err := p.GenCRL(ctx); err != nil {
		s.log.Warn("could not renew the CRL: OpenVPN rejects every client once it ends", "file", file, "err", err)
		return
	}
	s.log.Info("CRL renewed before its end", "file", file)
}

// WatchCRLs renews the OpenVPN servers' own CRLs before they end: at start
// and then every hour.
func (h *Host) WatchCRLs(ctx context.Context) {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		for _, b := range h.list() {
			if s, ok := b.(*Server); ok {
				s.renewCRL(ctx, time.Now())
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
