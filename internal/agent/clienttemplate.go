package agent

import (
	"errors"
	"net/http"
	"os"

	"github.com/shuricksumy/trapdoor/internal/api"
	"github.com/shuricksumy/trapdoor/internal/httpx"
	"github.com/shuricksumy/trapdoor/internal/ovpn"
	"github.com/shuricksumy/trapdoor/internal/serverconf"
)

// client-template.txt is the start of every .ovpn profile (remote host and
// port, proto, client options). The profile generator reads it at every
// download, so a saved change needs no OpenVPN restart; devices get it when
// they download their profile again.
func (s *Server) registerClientTemplateRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /client-template", s.handleGetClientTemplate)
	mux.HandleFunc("POST /client-template/check", s.handleCheckClientTemplate)
	mux.HandleFunc("PUT /client-template", s.handleSaveClientTemplate)
	mux.HandleFunc("GET /client-template/backups", s.handleClientTemplateBackups)
	mux.HandleFunc("GET /client-template/backups/{name}", s.handleGetClientTemplateBackup)
}

// checkTemplate compares raw with the server's current server.conf.
func (s *Server) checkTemplate(raw string) []serverconf.Problem {
	conf, _ := os.ReadFile(s.conf.Path) // missing before setup: no comparison
	return ovpn.CheckTemplate(raw, string(conf))
}

func (s *Server) handleGetClientTemplate(w http.ResponseWriter, _ *http.Request) {
	raw, ver, err := s.tmpl.Read()
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	probs := []api.ConfigProblem{}
	if raw != "" { // before setup there is no template yet
		probs = toProblems(s.checkTemplate(raw))
	}
	httpx.WriteJSON(w, http.StatusOK, api.ClientTemplate{Raw: raw, Version: ver, Problems: probs})
}

func (s *Server) handleCheckClientTemplate(w http.ResponseWriter, r *http.Request) {
	var u api.ClientTemplateUpdate
	if !decodeBody(w, r, &u) {
		return
	}
	httpx.WriteJSON(w, http.StatusOK, api.ConfigCheck{Raw: u.Raw, Problems: toProblems(s.checkTemplate(u.Raw))})
}

func (s *Server) handleSaveClientTemplate(w http.ResponseWriter, r *http.Request) {
	var u api.ClientTemplateUpdate
	if !decodeBody(w, r, &u) {
		return
	}
	if problems := s.checkTemplate(u.Raw); serverconf.HasErrors(problems) {
		httpx.WriteJSON(w, http.StatusUnprocessableEntity, struct {
			Error    string              `json:"error"`
			Problems []api.ConfigProblem `json:"problems"`
		}{"the template has errors and was not saved", toProblems(problems)})
		return
	}
	if _, err := s.tmpl.Write(u.Raw, u.BaseVersion); err != nil {
		if errors.Is(err, serverconf.ErrConflict) {
			httpx.WriteError(w, http.StatusConflict, err.Error())
			return
		}
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.log.Info("client-template.txt saved")
	s.handleGetClientTemplate(w, r)
}

func (s *Server) handleClientTemplateBackups(w http.ResponseWriter, _ *http.Request) {
	list, err := s.tmpl.Backups()
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	out := make([]api.ConfigBackup, 0, len(list))
	for _, b := range list {
		out = append(out, api.ConfigBackup(b))
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

func (s *Server) handleGetClientTemplateBackup(w http.ResponseWriter, r *http.Request) {
	raw, err := s.tmpl.ReadBackup(r.PathValue("name"))
	if err != nil {
		if errors.Is(err, serverconf.ErrInvalid) {
			httpx.WriteError(w, http.StatusNotFound, err.Error())
			return
		}
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	httpx.WriteJSON(w, http.StatusOK, struct {
		Raw string `json:"raw"`
	}{raw})
}
