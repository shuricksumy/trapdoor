package web

import (
	"net/http"

	"github.com/shuricksumy/trapdoor/internal/api"
	"github.com/shuricksumy/trapdoor/internal/history"
	"github.com/shuricksumy/trapdoor/internal/httpx"
	"github.com/shuricksumy/trapdoor/internal/pki"
	"github.com/shuricksumy/trapdoor/internal/store"
)

// refusedDays is how far back a client's page lists refused attempts.
const refusedDays = 30

// ClientHistory is GET /api/v1/servers/{server}/history/client/{name}: what
// was recorded about one client, for its page.
type ClientHistory struct {
	history.ClientRecord
	// Device is the app and platform it reported at its last connect (OpenVPN).
	Device string `json:"device,omitempty"`
	// Refused are its failed attempts of the last 30 days (OpenVPN).
	Refused []store.AttemptRow `json:"refused"`
}

func (s *Server) handleClientHistory(w http.ResponseWriter, r *http.Request) {
	ctx, server, name := r.Context(), r.PathValue("server"), r.PathValue("name")
	if !pki.ValidName(name) {
		httpx.WriteError(w, http.StatusBadRequest, "invalid name")
		return
	}
	rec, err := s.stats(r).Client(ctx, name)
	if err != nil {
		s.queryError(w, err)
		return
	}
	out := ClientHistory{ClientRecord: rec, Refused: []store.AttemptRow{}}
	if out.Device, err = s.Stats.DB.LastDetail(ctx, server, name, api.ConnOK); err != nil {
		s.queryError(w, err)
		return
	}
	rows, err := s.Stats.DB.ClientAttempts(ctx, server, name, s.Now().AddDate(0, 0, -refusedDays))
	if err != nil {
		s.queryError(w, err)
		return
	}
	for _, a := range rows {
		if a.Kind != api.ConnOK && a.Kind != api.ConnLost {
			out.Refused = append(out.Refused, a)
		}
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}
