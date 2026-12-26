package web

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/shuricksumy/trapdoor/internal/api"
	"github.com/shuricksumy/trapdoor/internal/httpx"
	"github.com/shuricksumy/trapdoor/internal/pki"
)

const (
	maxNote = 2000 // characters of a client's note
	// downAfter: an always-on client counts as down only after this long, so
	// a reconnect or a restart of the server stays quiet.
	downAfter = 5 * time.Minute
)

func (s *Server) registerClientInfoRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/servers/{server}/client-info", s.handleClientInfos)
	mux.HandleFunc("PUT /api/v1/servers/{server}/client-info/{name}", s.handleSetClientInfo)
	mux.HandleFunc("GET /api/v1/servers/{server}/down", s.handleDown)
}

func (s *Server) handleClientInfos(w http.ResponseWriter, r *http.Request) {
	m, err := s.Stats.DB.ClientInfos(r.Context(), r.PathValue("server"))
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	httpx.WriteJSON(w, http.StatusOK, m)
}

// handleSetClientInfo changes what the body has: {"note"} and / or {"always_on"}.
func (s *Server) handleSetClientInfo(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Note     *string `json:"note"`
		AlwaysOn *bool   `json:"always_on"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	server, name := r.PathValue("server"), r.PathValue("name")
	if !pki.ValidName(name) {
		httpx.WriteError(w, http.StatusBadRequest, "invalid name")
		return
	}
	if req.Note != nil {
		n := strings.TrimSpace(strings.ReplaceAll(*req.Note, "\r\n", "\n"))
		if utf8.RuneCountInString(n) > maxNote {
			httpx.WriteError(w, http.StatusBadRequest, fmt.Sprintf("a note has at most %d characters", maxNote))
			return
		}
		req.Note = &n
	}
	if err := s.Stats.DB.SetClientInfo(r.Context(), server, name, req.Note, req.AlwaysOn); err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.audit(r, "client.info", server+"/"+name)
	m, err := s.Stats.DB.ClientInfos(r.Context(), server)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	httpx.WriteJSON(w, http.StatusOK, m[name])
}

// handleDown lists a server's always-on clients that are offline (as in GET
// /api/v1/servers, for this server only).
func (s *Server) handleDown(w http.ResponseWriter, r *http.Request) {
	info, err := s.Agent.Info(r.Context())
	if err != nil {
		s.agentError(w, err)
		return
	}
	for _, si := range info.Servers {
		if si.ID != r.PathValue("server") {
			continue
		}
		sum := api.ServerSummary{ServerInfo: si}
		s.summarize(r.Context(), &sum)
		if sum.Down == nil {
			sum.Down = []api.DownClient{}
		}
		httpx.WriteJSON(w, http.StatusOK, sum.Down)
		return
	}
	httpx.WriteError(w, http.StatusNotFound, "no such server")
}

// downClients are the always-on clients among offline (client → display
// name) that have been away for a while, the longest first.
func (s *Server) downClients(ctx context.Context, server string, offline map[string]string) []api.DownClient {
	infos, err := s.Stats.DB.ClientInfos(ctx, server)
	if err != nil {
		s.Log.Warn("always-on clients", "server", server, "err", err)
		return nil
	}
	var out []api.DownClient
	for name, label := range offline {
		if !infos[name].AlwaysOn {
			continue
		}
		d := api.DownClient{Name: name, Label: label}
		if end, err := s.Stats.DB.LastDisconnect(ctx, server, name); err == nil && !end.IsZero() {
			if s.Now().Sub(end) < downAfter {
				continue
			}
			d.Since = &end
		}
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Since == nil || b.Since == nil || a.Since.Equal(*b.Since) {
			if (a.Since == nil) != (b.Since == nil) {
				return a.Since == nil
			}
			return a.Name < b.Name
		}
		return a.Since.Before(*b.Since)
	})
	return out
}
