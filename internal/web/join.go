package web

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/shuricksumy/trapdoor/internal/agent"
	"github.com/shuricksumy/trapdoor/internal/api"
	"github.com/shuricksumy/trapdoor/internal/httpx"
)

// Nodes join by themselves: a node sends a join token (one-time, made in the
// UI, or the TD_JOIN_SECRET of this web process for nodes started with it),
// its address, certificate fingerprint and agent token. The web UI then
// connects to it with that pinned certificate, as for a node added by hand.

const (
	joinTokenTTL = 24 * time.Hour
	maxJoinTTL   = 30 * 24 * time.Hour
)

func joinHash(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

// handleJoinToken makes a one-time join token (shown once).
func (s *Server) handleJoinToken(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name  string `json:"name"`
		Hours int    `json:"hours"`
	}
	if r.ContentLength != 0 && !decodeJSON(w, r, &req) {
		return
	}
	if req.Name != "" && !hostPattern.MatchString(req.Name) {
		httpx.WriteError(w, http.StatusBadRequest, "name: lower-case letters, digits and dashes, starting with a letter, at most 31")
		return
	}
	ttl := joinTokenTTL
	if req.Hours > 0 {
		ttl = min(time.Duration(req.Hours)*time.Hour, maxJoinTTL)
	}
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	tok := "tdj_" + base64.RawURLEncoding.EncodeToString(b)
	now := s.Now()
	if err := s.Stats.DB.CreateJoinToken(r.Context(), joinHash(tok), req.Name, now.Unix(), now.Add(ttl).Unix()); err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.audit(r, "node.token", req.Name)
	httpx.WriteJSON(w, http.StatusCreated, api.JoinToken{Token: tok, Name: req.Name, ExpiresAt: now.Add(ttl).UTC()})
}

// admission is how a node was let in.
type admission struct {
	known    bool // a node that is there already
	useToken bool // with a one-time token, used up when it worked
}

// admitNode checks a node's name, fingerprint and proof, and tidies req. On
// an error the status says what to answer.
func (s *Server) admitNode(ctx context.Context, req *api.JoinRequest, ip string) (admission, int, error) {
	req.Name = strings.TrimSpace(req.Name)
	if !hostPattern.MatchString(req.Name) {
		return admission{}, http.StatusBadRequest, errors.New("name: lower-case letters, digits and dashes, starting with a letter, at most 31")
	}
	fp, err := agent.NormalizeFingerprint(req.Fingerprint)
	if err != nil {
		return admission{}, http.StatusBadRequest, err
	}
	req.Fingerprint = fp
	if strings.TrimSpace(req.AgentToken) == "" {
		return admission{}, http.StatusUnauthorized, errors.New("the node's agent token is missing")
	}
	// Allowed: the same node again (its pinned certificate and its agent
	// token), the shared secret, or an unused token. Checked before anything
	// connects to the address in the request.
	if s.Hosts.IsKnownHost(req.Name, fp, req.AgentToken) {
		return admission{known: true}, 0, nil // a restart of a known node
	}
	if s.JoinSecret != "" && subtle.ConstantTimeCompare([]byte(req.Token), []byte(s.JoinSecret)) == 1 {
		return admission{}, 0, nil // started with this web UI's TD_JOIN_SECRET
	}
	ok, err := s.Stats.DB.JoinTokenFor(ctx, joinHash(req.Token), req.Name, s.Now().Unix())
	if err != nil {
		// Not the node's fault: it tries again.
		return admission{}, http.StatusInternalServerError, err
	}
	if !ok {
		s.Log.Warn("node join refused", "node", req.Name, "ip", ip)
		return admission{}, http.StatusUnauthorized, errors.New("invalid, used or expired join token")
	}
	return admission{useToken: true}, 0, nil
}

func (s *Server) useJoinToken(ctx context.Context, a admission, token string) {
	if a.useToken {
		_, _ = s.Stats.DB.UseJoinToken(ctx, joinHash(token), s.Now().Unix())
	}
}

// handleJoin is called by a node (no login: the join token is the proof).
func (s *Server) handleJoin(w http.ResponseWriter, r *http.Request) {
	if s.Hosts == nil {
		httpx.WriteError(w, http.StatusNotImplemented, "nodes are not available")
		return
	}
	var req api.JoinRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	ctx := r.Context()
	adm, status, err := s.admitNode(ctx, &req, s.clientIP(r))
	if err != nil {
		httpx.WriteError(w, status, err.Error())
		return
	}
	st, err := s.join(ctx, req, adm)
	if err != nil {
		httpx.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, st)
}

// join adds a node that was let in and that this web UI connects to.
func (s *Server) join(ctx context.Context, req api.JoinRequest, adm admission) (api.HostStatus, error) {
	st, err := s.Hosts.AddHost(ctx, api.Host{Name: req.Name, URL: req.URL, Token: req.AgentToken, Fingerprint: req.Fingerprint})
	if err != nil {
		return st, err
	}
	s.useJoinToken(ctx, adm, req.Token)
	s.Log.Info("node joined", "node", st.Name, "url", st.URL, "machine", st.Machine)
	return st, nil
}
