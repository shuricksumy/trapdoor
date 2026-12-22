package agent

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"

	"github.com/shuricksumy/trapdoor/internal/api"
	"github.com/shuricksumy/trapdoor/internal/httpx"
	"github.com/shuricksumy/trapdoor/internal/pki"
)

// Certificate settings (lifetimes, name fields) live in <pki>/vars, in
// easyrsa's format: the native PKI reads them, and so does easyrsa when
// someone runs it on the same directory.

func (s *Server) registerPKISettingsRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /pki/settings", s.handleGetPKISettings)
	mux.HandleFunc("PUT /pki/settings", s.handleSetPKISettings)
}

// pkiDir is the PKI's directory: the open store's, else the configured one.
func (s *Server) pkiDir() string {
	if d, ok := s.PKI().(interface{ Dir() string }); ok {
		return d.Dir()
	}
	return s.cfg.PKIDir
}

var errBadSettings = errors.New("invalid certificate settings")

// pkiDefaults are the built-in values (pki.Default*).
func pkiDefaults() api.PKISettings {
	return api.PKISettings{
		CADays:   int(pki.DefaultCAValidity.Hours() / 24),
		CertDays: int(pki.DefaultCertValidity.Hours() / 24),
		CRLDays:  int(pki.DefaultCRLValidity.Hours() / 24),
		DN:       pki.DNCNOnly,
	}
}

func toVars(p api.PKISettings) pki.Vars {
	return pki.Vars{CADays: p.CADays, CertDays: p.CertDays, CRLDays: p.CRLDays, DN: p.DN,
		Country: p.Country, Province: p.Province, City: p.City, Org: p.Org, OU: p.OU, Email: p.Email}
}

func fromVars(v pki.Vars) api.PKISettings {
	return api.PKISettings{CADays: v.CADays, CertDays: v.CertDays, CRLDays: v.CRLDays, DN: v.DN,
		Country: v.Country, Province: v.Province, City: v.City, Org: v.Org, OU: v.OU, Email: v.Email}
}

func (s *Server) pkiSettings(ctx context.Context) (api.PKISettingsInfo, error) {
	v, exists, problems, unused, err := pki.ReadVars(s.pkiDir())
	if err != nil {
		return api.PKISettingsInfo{}, err
	}
	def := pkiDefaults()
	file := fromVars(v)
	out := api.PKISettingsInfo{
		Settings: file, Defaults: def, InFile: file,
		File: filepath.Join(s.pkiDir(), pki.VarsFile), Exists: exists,
		Problems: append([]string{}, problems...), Unused: append([]string{}, unused...),
	}
	out.Settings.CADays = cmp.Or(file.CADays, def.CADays)
	out.Settings.CertDays = cmp.Or(file.CertDays, def.CertDays)
	out.Settings.CRLDays = cmp.Or(file.CRLDays, def.CRLDays)
	out.Settings.DN = cmp.Or(file.DN, def.DN)
	if p := s.PKI(); p != nil {
		out.HasCA = true
		if ca, err := p.CAInfo(ctx); err == nil {
			out.CAName = ca.Name
			end := ca.NotAfter
			out.CAEnd = &end
		}
	}
	return out, nil
}

func (s *Server) handleGetPKISettings(w http.ResponseWriter, r *http.Request) {
	out, err := s.pkiSettings(r.Context())
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

// writePKISettings saves the settings to <pki>/vars. With a CA, its lifetime
// cannot change any more: the file's value stays.
func (s *Server) writePKISettings(p api.PKISettings) error {
	v := toVars(p)
	if s.PKI() != nil {
		cur, _, _, _, err := pki.ReadVars(s.pkiDir())
		if err != nil {
			return err
		}
		v.CADays = cur.CADays
	}
	if err := v.Validate(); err != nil {
		return fmt.Errorf("%w: %v", errBadSettings, err)
	}
	return pki.WriteVars(s.pkiDir(), v)
}

func (s *Server) handleSetPKISettings(w http.ResponseWriter, r *http.Request) {
	var req api.PKISettings
	if !decodeBody(w, r, &req) {
		return
	}
	p := s.PKI()
	if p == nil {
		httpx.WriteError(w, http.StatusConflict, "there is no certificate authority yet; set the server up first")
		return
	}
	if err := s.writePKISettings(req); err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, errBadSettings) {
			status = http.StatusBadRequest
		}
		httpx.WriteError(w, status, err.Error())
		return
	}
	// a new CRL with the new lifetime right away
	if err := p.GenCRL(r.Context()); err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "saved, but the CRL could not be renewed: "+err.Error())
		return
	}
	s.log.Info("certificate settings saved", "file", filepath.Join(s.pkiDir(), pki.VarsFile))
	out, err := s.pkiSettings(r.Context())
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}
