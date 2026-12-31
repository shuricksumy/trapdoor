package web

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/shuricksumy/trapdoor/internal/api"
	"github.com/shuricksumy/trapdoor/internal/httpx"
)

func (s *Server) registerServerRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/servers/{server}/server/config", s.handleGetServerConfig)
	mux.HandleFunc("POST /api/v1/servers/{server}/server/config/check", s.handleCheckServerConfig)
	mux.HandleFunc("PUT /api/v1/servers/{server}/server/config", s.handleSaveServerConfig)
	mux.HandleFunc("POST /api/v1/servers/{server}/server/restart", s.handleRestartServer)
	mux.HandleFunc("GET /api/v1/servers/{server}/server/backups", s.adminOnly(s.handleConfigBackups))
	mux.HandleFunc("GET /api/v1/servers/{server}/server/backups/{name}", s.adminOnly(s.handleConfigBackup))
	mux.HandleFunc("GET /api/v1/servers/{server}/setup", s.handleSetupStatus)
	mux.HandleFunc("POST /api/v1/servers/{server}/setup", s.handleSetup)
	mux.HandleFunc("GET /api/v1/servers/{server}/firewall", s.handleGetFirewall)
	mux.HandleFunc("PUT /api/v1/servers/{server}/firewall", s.handleSetFirewall)
	mux.HandleFunc("GET /api/v1/servers/{server}/scripts", s.handleScripts)
	mux.HandleFunc("PUT /api/v1/servers/{server}/scripts", s.handleSetScripts)
	mux.HandleFunc("POST /api/v1/servers/{server}/firewall/addresses", s.handleAssignAddresses)
	mux.HandleFunc("GET /api/v1/servers/{server}/client-template", s.adminOnly(s.handleGetClientTemplate))
	mux.HandleFunc("POST /api/v1/servers/{server}/client-template/check", s.handleCheckClientTemplate)
	mux.HandleFunc("PUT /api/v1/servers/{server}/client-template", s.handleSaveClientTemplate)
	mux.HandleFunc("GET /api/v1/servers/{server}/client-template/backups", s.adminOnly(s.handleClientTemplateBackups))
	mux.HandleFunc("GET /api/v1/servers/{server}/client-template/backups/{name}", s.adminOnly(s.handleClientTemplateBackup))
}

func (s *Server) handleGetServerConfig(w http.ResponseWriter, r *http.Request) {
	c, err := s.agent(r).ServerConfig(r.Context())
	if err != nil {
		s.agentError(w, err)
		return
	}
	if !isAdmin(r) {
		c.Raw = "" // may have a key or password in it; the settings do not
	}
	httpx.WriteJSON(w, http.StatusOK, c)
}

func (s *Server) handleCheckServerConfig(w http.ResponseWriter, r *http.Request) {
	var u api.ServerConfigUpdate
	if !decodeJSON(w, r, &u) {
		return
	}
	c, err := s.agent(r).CheckServerConfig(r.Context(), u)
	if err != nil {
		s.agentError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, c)
}

// handleSaveServerConfig checks first so the answer can list the problems.
func (s *Server) handleSaveServerConfig(w http.ResponseWriter, r *http.Request) {
	var u api.ServerConfigUpdate
	if !decodeJSON(w, r, &u) {
		return
	}
	chk, err := s.agent(r).CheckServerConfig(r.Context(), u)
	if err != nil {
		s.agentError(w, err)
		return
	}
	for _, p := range chk.Problems {
		if p.Error {
			httpx.WriteJSON(w, http.StatusUnprocessableEntity, struct {
				Error    string              `json:"error"`
				Problems []api.ConfigProblem `json:"problems"`
			}{"the config has errors and was not saved", chk.Problems})
			return
		}
	}
	c, err := s.agent(r).SaveServerConfig(r.Context(), u)
	if err != nil {
		s.agentError(w, err)
		return
	}
	s.audit(r, "server.config.save", "server.conf")
	httpx.WriteJSON(w, http.StatusOK, c)
}

func (s *Server) handleRestartServer(w http.ResponseWriter, r *http.Request) {
	var req api.RestartRequest
	if r.ContentLength != 0 && !decodeJSON(w, r, &req) {
		return
	}
	s.audit(r, "server.restart", r.PathValue("server"))
	res, err := s.agent(r).RestartServer(r.Context(), req)
	if err != nil {
		s.agentError(w, err)
		return
	}
	if !res.OK {
		s.Log.Warn("OpenVPN restart failed", "error", res.Error, "rolled_back", res.RolledBack)
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}

func (s *Server) handleConfigBackups(w http.ResponseWriter, r *http.Request) {
	list, err := s.agent(r).ConfigBackups(r.Context())
	if err != nil {
		s.agentError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, list)
}

func (s *Server) handleConfigBackup(w http.ResponseWriter, r *http.Request) {
	raw, err := s.agent(r).ConfigBackup(r.Context(), r.PathValue("name"))
	if err != nil {
		s.agentError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, struct {
		Raw string `json:"raw"`
	}{raw})
}

func (s *Server) handleSetupStatus(w http.ResponseWriter, r *http.Request) {
	st, err := s.agent(r).SetupStatus(r.Context())
	if err != nil {
		s.agentError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, st)
}

func (s *Server) handleSetup(w http.ResponseWriter, r *http.Request) {
	var req api.SetupRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	s.audit(r, "server.setup", req.PublicHost)
	res, err := s.agent(r).Setup(r.Context(), req)
	if err != nil {
		s.agentError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}

func (s *Server) handleGetFirewall(w http.ResponseWriter, r *http.Request) {
	st, err := s.agent(r).Firewall(r.Context())
	if err != nil {
		s.agentError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, st)
}

func (s *Server) handleSetFirewall(w http.ResponseWriter, r *http.Request) {
	var p api.FirewallPolicy
	if !decodeJSON(w, r, &p) {
		return
	}
	st, err := s.agent(r).SetFirewall(r.Context(), p)
	if err != nil {
		s.agentError(w, err)
		return
	}
	s.audit(r, "firewall.save", fmt.Sprintf("enabled=%t default=%s rules=%d", p.Enabled, p.Default, len(p.Rules)))
	httpx.WriteJSON(w, http.StatusOK, st)
}

func (s *Server) handleAssignAddresses(w http.ResponseWriter, r *http.Request) {
	var req api.AssignAddresses
	if !decodeJSON(w, r, &req) {
		return
	}
	st, err := s.agent(r).AssignAddresses(r.Context(), req.Names)
	if err != nil {
		s.agentError(w, err)
		return
	}
	s.audit(r, "firewall.addresses", strings.Join(req.Names, ","))
	httpx.WriteJSON(w, http.StatusOK, st)
}

func (s *Server) handleScripts(w http.ResponseWriter, r *http.Request) {
	st, err := s.agent(r).Scripts(r.Context())
	if err != nil {
		s.agentError(w, err)
		return
	}
	if !isAdmin(r) {
		st.Up, st.Down = "", "" // may have a password in them
	}
	httpx.WriteJSON(w, http.StatusOK, st)
}

func (s *Server) handleSetScripts(w http.ResponseWriter, r *http.Request) {
	var in api.Scripts
	if !decodeJSON(w, r, &in) {
		return
	}
	st, err := s.agent(r).SetScripts(r.Context(), in)
	if err != nil {
		s.agentError(w, err)
		return
	}
	s.audit(r, "scripts.save", fmt.Sprintf("dns=%s dot=%t isolate=%t up=%dB down=%dB", in.DNSRedirect, in.BlockDoT, in.Isolate, len(in.Up), len(in.Down)))
	httpx.WriteJSON(w, http.StatusOK, st)
}
