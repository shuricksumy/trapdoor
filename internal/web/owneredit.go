package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/shuricksumy/trapdoor/internal/api"
	"github.com/shuricksumy/trapdoor/internal/httpx"
	"github.com/shuricksumy/trapdoor/internal/pki"
	"github.com/shuricksumy/trapdoor/internal/store"
)

// Adding, changing and deleting people and places, and assigning clients to them.

// ownerRequest creates or changes a person or place; nil keeps the value.
type ownerRequest struct {
	Kind  *string `json:"kind"`
	Name  *string `json:"name"`
	Email *string `json:"email"`
	Note  *string `json:"note"`
}

func (req ownerRequest) apply(o *store.Owner) error {
	if req.Kind != nil {
		o.Kind = *req.Kind
	}
	if o.Kind != store.OwnerPerson && o.Kind != store.OwnerPlace {
		return errors.New("kind: person or place")
	}
	if req.Name != nil {
		o.Name = strings.TrimSpace(*req.Name)
	}
	if err := oneLine("name", o.Name, maxOwnerName); err != nil {
		return err
	}
	if o.Name == "" {
		return errors.New("a name is needed")
	}
	if req.Email != nil {
		addr, err := oneAddress(*req.Email)
		if err != nil {
			return err
		}
		o.Email = addr
	}
	if req.Note != nil {
		o.Note = strings.TrimSpace(strings.ReplaceAll(*req.Note, "\r\n", "\n"))
	}
	if utf8.RuneCountInString(o.Note) > maxNote {
		return fmt.Errorf("a note has at most %d characters", maxNote)
	}
	return nil
}

func oneLine(what, v string, limit int) error {
	if utf8.RuneCountInString(v) > limit || strings.ContainsFunc(v, unicode.IsControl) {
		return fmt.Errorf("%s: one line, at most %d characters", what, limit)
	}
	return nil
}

func (s *Server) handleAddOwner(w http.ResponseWriter, r *http.Request) {
	var req ownerRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	o := store.Owner{CreatedAt: s.Now().UTC().Truncate(time.Second)}
	if err := req.apply(&o); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	id, err := s.Stats.DB.AddOwner(r.Context(), o)
	if err != nil {
		ownerSaveError(w, err)
		return
	}
	o.ID = id
	s.audit(r, "owner.add", o.Name)
	httpx.WriteJSON(w, http.StatusCreated, o)
}

func ownerSaveError(w http.ResponseWriter, err error) {
	status := http.StatusInternalServerError
	if errors.Is(err, store.ErrOwnerName) {
		status = http.StatusConflict
	}
	httpx.WriteError(w, status, err.Error())
}

// owner is the person or place in the URL; false: answered with an error.
func (s *Server) owner(w http.ResponseWriter, r *http.Request) (store.Owner, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "invalid id")
		return store.Owner{}, false
	}
	o, ok, err := s.Stats.DB.Owner(r.Context(), id)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return o, false
	}
	if !ok {
		httpx.WriteError(w, http.StatusNotFound, "no such person or place")
	}
	return o, ok
}

func (s *Server) handleUpdateOwner(w http.ResponseWriter, r *http.Request) {
	var req ownerRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	o, ok := s.owner(w, r)
	if !ok {
		return
	}
	if err := req.apply(&o); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.Stats.DB.UpdateOwner(r.Context(), o); err != nil {
		ownerSaveError(w, err)
		return
	}
	s.audit(r, "owner.update", o.Name)
	httpx.WriteJSON(w, http.StatusOK, o)
}

// handleRemoveOwner deletes the person or place only: its clients stay as
// they are and keep working.
func (s *Server) handleRemoveOwner(w http.ResponseWriter, r *http.Request) {
	o, ok := s.owner(w, r)
	if !ok {
		return
	}
	if err := s.Stats.DB.RemoveOwner(r.Context(), o.ID); err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.audit(r, "owner.remove", o.Name)
	w.WriteHeader(http.StatusNoContent)
}

// handleAssign gives clients to a person or place, or takes them away.
func (s *Server) handleAssign(w http.ResponseWriter, r *http.Request) {
	if o, ok := s.owner(w, r); ok {
		s.assign(w, r, "owner.clients", o.Name, o.ID, s.Stats.DB.AssignClients)
	}
}

// assign answers POST …/{id}/clients of an owner or a device.
func (s *Server) assign(w http.ResponseWriter, r *http.Request, action, name string, id int64,
	save func(ctx context.Context, id int64, add, remove []store.ClientKey, alwaysOn bool) error) {
	var req struct {
		Add      []store.ClientKey `json:"add"`
		Remove   []store.ClientKey `json:"remove"`
		AlwaysOn bool              `json:"always_on"` // mark the added ones always on
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if n := len(req.Add) + len(req.Remove); n == 0 || n > maxAssign {
		httpx.WriteError(w, http.StatusBadRequest, fmt.Sprintf("add or remove 1 to %d clients", maxAssign))
		return
	}
	if len(req.Add) > 0 {
		info, err := s.Agent.Info(r.Context())
		if err != nil {
			s.agentError(w, err)
			return
		}
		for _, k := range req.Add {
			if !slices.ContainsFunc(info.Servers, func(si api.ServerInfo) bool { return si.ID == k.Server }) {
				httpx.WriteError(w, http.StatusBadRequest, fmt.Sprintf("no server %q", k.Server))
				return
			}
			if !pki.ValidName(k.Name) {
				httpx.WriteError(w, http.StatusBadRequest, fmt.Sprintf("invalid client name %q", k.Name))
				return
			}
		}
	}
	if err := save(r.Context(), id, req.Add, req.Remove, req.AlwaysOn); err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	var what []string
	for _, k := range req.Add {
		what = append(what, "+"+k.Server+"/"+k.Name)
	}
	for _, k := range req.Remove {
		what = append(what, "-"+k.Server+"/"+k.Name)
	}
	if len(what) > 10 {
		what = append(what[:10], fmt.Sprintf("and %d more", len(what)-10))
	}
	s.audit(r, action, name+": "+strings.Join(what, " "))
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleSetPurpose(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Purpose string `json:"purpose"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	p := strings.TrimSpace(req.Purpose)
	if err := oneLine("purpose", p, maxPurpose); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	id := r.PathValue("server")
	info, err := s.Agent.Info(r.Context())
	if err != nil {
		s.agentError(w, err)
		return
	}
	if !slices.ContainsFunc(info.Servers, func(si api.ServerInfo) bool { return si.ID == id }) {
		httpx.WriteError(w, http.StatusNotFound, "no such server")
		return
	}
	if err := s.Stats.DB.SetPurpose(r.Context(), id, p); err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.audit(r, "server.purpose", p)
	httpx.WriteJSON(w, http.StatusOK, map[string]string{"purpose": p})
}
