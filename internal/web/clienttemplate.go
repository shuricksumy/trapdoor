package web

import (
	"net/http"

	"github.com/shuricksumy/trapdoor/internal/api"
	"github.com/shuricksumy/trapdoor/internal/httpx"
)

// client-template.txt: the start of every OpenVPN profile (remote host and
// port, proto, client options). The agent checks and saves it with backups.

func (s *Server) handleGetClientTemplate(w http.ResponseWriter, r *http.Request) {
	t, err := s.agent(r).ClientTemplate(r.Context())
	if err != nil {
		s.agentError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, t)
}

func (s *Server) handleCheckClientTemplate(w http.ResponseWriter, r *http.Request) {
	var u api.ClientTemplateUpdate
	if !decodeJSON(w, r, &u) {
		return
	}
	c, err := s.agent(r).CheckClientTemplate(r.Context(), u)
	if err != nil {
		s.agentError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, c)
}

func (s *Server) handleSaveClientTemplate(w http.ResponseWriter, r *http.Request) {
	var u api.ClientTemplateUpdate
	if !decodeJSON(w, r, &u) {
		return
	}
	// Check first so the answer can list the problems.
	chk, err := s.agent(r).CheckClientTemplate(r.Context(), u)
	if err != nil {
		s.agentError(w, err)
		return
	}
	for _, p := range chk.Problems {
		if p.Error {
			httpx.WriteJSON(w, http.StatusUnprocessableEntity, struct {
				Error    string              `json:"error"`
				Problems []api.ConfigProblem `json:"problems"`
			}{"the template has errors and was not saved", chk.Problems})
			return
		}
	}
	t, err := s.agent(r).SaveClientTemplate(r.Context(), u)
	if err != nil {
		s.agentError(w, err)
		return
	}
	s.audit(r, "server.client_template.save", "client-template.txt")
	httpx.WriteJSON(w, http.StatusOK, t)
}

func (s *Server) handleClientTemplateBackups(w http.ResponseWriter, r *http.Request) {
	list, err := s.agent(r).ClientTemplateBackups(r.Context())
	if err != nil {
		s.agentError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, list)
}

func (s *Server) handleClientTemplateBackup(w http.ResponseWriter, r *http.Request) {
	raw, err := s.agent(r).ClientTemplateBackup(r.Context(), r.PathValue("name"))
	if err != nil {
		s.agentError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, struct {
		Raw string `json:"raw"`
	}{raw})
}
