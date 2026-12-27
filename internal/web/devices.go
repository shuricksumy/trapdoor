package web

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/shuricksumy/trapdoor/internal/api"
	"github.com/shuricksumy/trapdoor/internal/httpx"
	"github.com/shuricksumy/trapdoor/internal/store"
)

// Devices: a phone, laptop or router with its connections on any server. It
// belongs to a person, a place or nobody (see owners.go).

// deviceRequest creates or changes a device; nil keeps the value.
type deviceRequest struct {
	Name    *string `json:"name"`
	Comment *string `json:"comment"`
	OwnerID *int64  `json:"owner_id"` // 0: nobody
}

// apply checks req and changes d; an error is the caller's mistake.
func (s *Server) applyDevice(r *http.Request, req deviceRequest, d *store.Device) (status int, err error) {
	if req.Name != nil {
		d.Name = strings.TrimSpace(*req.Name)
	}
	if err := oneLine("name", d.Name, maxOwnerName); err != nil {
		return http.StatusBadRequest, err
	}
	if d.Name == "" {
		return http.StatusBadRequest, errors.New("a name is needed")
	}
	if req.Comment != nil {
		d.Comment = strings.TrimSpace(strings.ReplaceAll(*req.Comment, "\r\n", "\n"))
	}
	if utf8.RuneCountInString(d.Comment) > maxNote {
		return http.StatusBadRequest, fmt.Errorf("a comment has at most %d characters", maxNote)
	}
	if req.OwnerID != nil {
		d.OwnerID = *req.OwnerID
		if d.OwnerID != 0 {
			_, ok, err := s.Stats.DB.Owner(r.Context(), d.OwnerID)
			if err != nil {
				return http.StatusInternalServerError, err
			}
			if !ok {
				return http.StatusBadRequest, errors.New("no such person or place")
			}
		}
	}
	return 0, nil
}

func (s *Server) handleAddDevice(w http.ResponseWriter, r *http.Request) {
	var req deviceRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	d := store.Device{CreatedAt: s.Now().UTC().Truncate(time.Second)}
	if status, err := s.applyDevice(r, req, &d); err != nil {
		httpx.WriteError(w, status, err.Error())
		return
	}
	id, err := s.Stats.DB.AddDevice(r.Context(), d)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	d.ID = id
	s.audit(r, "device.add", d.Name)
	httpx.WriteJSON(w, http.StatusCreated, d)
}

// device is the one in the URL; false: answered with an error.
func (s *Server) device(w http.ResponseWriter, r *http.Request) (store.Device, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "invalid id")
		return store.Device{}, false
	}
	d, ok, err := s.Stats.DB.Device(r.Context(), id)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return d, false
	}
	if !ok {
		httpx.WriteError(w, http.StatusNotFound, "no such device")
	}
	return d, ok
}

func (s *Server) handleUpdateDevice(w http.ResponseWriter, r *http.Request) {
	var req deviceRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	d, ok := s.device(w, r)
	if !ok {
		return
	}
	if status, err := s.applyDevice(r, req, &d); err != nil {
		httpx.WriteError(w, status, err.Error())
		return
	}
	if err := s.Stats.DB.UpdateDevice(r.Context(), d); err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.audit(r, "device.update", d.Name)
	httpx.WriteJSON(w, http.StatusOK, d)
}

// handleRemoveDevice deletes the device only: its connections keep working
// and stay with its person or place.
func (s *Server) handleRemoveDevice(w http.ResponseWriter, r *http.Request) {
	d, ok := s.device(w, r)
	if !ok {
		return
	}
	if err := s.Stats.DB.RemoveDevice(r.Context(), d.ID); err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.audit(r, "device.remove", d.Name)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleAssignDevice(w http.ResponseWriter, r *http.Request) {
	if d, ok := s.device(w, r); ok {
		s.assign(w, r, "device.clients", d.Name, d.ID, s.Stats.DB.AssignToDevice)
	}
}

func (s *Server) handleNodeInfos(w http.ResponseWriter, r *http.Request) {
	m, err := s.Stats.DB.NodeInfos(r.Context())
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	httpx.WriteJSON(w, http.StatusOK, m)
}

// handleSetNodeInfo says what a node is for ("" = the web UI's own node).
func (s *Server) handleSetNodeInfo(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Node        string `json:"node"`
		Description string `json:"description"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	text := strings.TrimSpace(req.Description)
	if err := oneLine("description", text, maxPurpose); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.Node != "" {
		info, err := s.Agent.Info(r.Context())
		if err != nil {
			s.agentError(w, err)
			return
		}
		if !slices.ContainsFunc(info.Hosts, func(h api.HostStatus) bool { return h.Name == req.Node }) {
			httpx.WriteError(w, http.StatusNotFound, "no such node")
			return
		}
	}
	if err := s.Stats.DB.SetNodeInfo(r.Context(), req.Node, text); err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.audit(r, "node.description", strings.TrimSpace(req.Node+" "+text))
	httpx.WriteJSON(w, http.StatusOK, map[string]string{"description": text})
}
