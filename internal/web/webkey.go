package web

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/shuricksumy/trapdoor/internal/agent"
	"github.com/shuricksumy/trapdoor/internal/api"
	"github.com/shuricksumy/trapdoor/internal/httpx"
)

// This web UI's own key. Nodes that know its fingerprint (TD_JOIN_FINGERPRINT
// in the files of Nodes → Add a node) check it before they send anything
// (agent/webkey.go), so they depend on no certificate authority and no proxy in
// between. It is made once and kept in the database, and so in its backups.
//
// A new key does not lock nodes out: connected ones are told about it through
// their connection, and the one before stays valid until an admin ends it.

const webKeySetting = "web_key"

type webKey struct {
	Cert    string    `json:"cert"` // PEM
	Key     string    `json:"key"`  // PEM
	Created time.Time `json:"created"`
}

type webKeyPair struct {
	Current  webKey  `json:"current"`
	Previous *webKey `json:"previous,omitempty"`
}

// loadedKey is a webKey ready for use.
type loadedKey struct {
	cert    tls.Certificate
	fp      string
	created time.Time
}

type webKeys struct {
	mu            sync.Mutex
	stored        webKeyPair
	current, prev *loadedKey
}

func newWebKey(now time.Time) (webKey, error) {
	cert, key, err := agent.NewSelfSigned("trapdoor web UI", x509.ExtKeyUsageClientAuth)
	return webKey{Cert: string(cert), Key: string(key), Created: now.UTC().Truncate(time.Second)}, err
}

func (k *webKey) load() (*loadedKey, error) {
	if k == nil {
		return nil, nil
	}
	c, err := tls.X509KeyPair([]byte(k.Cert), []byte(k.Key))
	if err != nil {
		return nil, err
	}
	return &loadedKey{cert: c, fp: agent.Fingerprint(c.Certificate[0]), created: k.Created}, nil
}

// saveLocked stores p and uses it.
func (s *Server) saveLocked(ctx context.Context, p webKeyPair) error {
	cur, err := p.Current.load()
	if err != nil {
		return err
	}
	prev, err := p.Previous.load()
	if err != nil {
		return err
	}
	if err := s.Stats.DB.SetSetting(ctx, webKeySetting, p); err != nil {
		return err
	}
	s.keys.stored, s.keys.current, s.keys.prev = p, cur, prev
	return nil
}

// ensureLocked reads the key, or makes it the first time.
func (s *Server) ensureLocked(ctx context.Context) error {
	if s.keys.current != nil {
		return nil
	}
	var p webKeyPair
	ok, err := s.Stats.DB.Setting(ctx, webKeySetting, &p)
	if err != nil {
		return err
	}
	if !ok {
		if p.Current, err = newWebKey(s.Now()); err != nil {
			return err
		}
		return s.saveLocked(ctx, p)
	}
	cur, err := p.Current.load()
	if err != nil {
		return err
	}
	prev, err := p.Previous.load()
	if err != nil {
		return err
	}
	s.keys.stored, s.keys.current, s.keys.prev = p, cur, prev
	return nil
}

// webKeyFor is the key for a node that expects want: that one while it is
// valid, else the current one (which the node then refuses).
func (s *Server) webKeyFor(ctx context.Context, want string) (*loadedKey, error) {
	s.keys.mu.Lock()
	defer s.keys.mu.Unlock()
	if err := s.ensureLocked(ctx); err != nil {
		return nil, err
	}
	if s.keys.prev != nil && s.keys.prev.fp == want {
		return s.keys.prev, nil
	}
	return s.keys.current, nil
}

func (s *Server) webKeyInfoLocked() api.WebKey {
	out := api.WebKey{Fingerprint: s.keys.current.fp, CreatedAt: s.keys.current.created}
	if p := s.keys.prev; p != nil {
		out.Previous = &api.WebKey{Fingerprint: p.fp, CreatedAt: p.created}
	}
	return out
}

// passWebKey gives a node that still checks the key before the current one.
func (s *Server) passWebKey(node, has string) {
	if has == "" {
		return // it does not check; an admin turns that on
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	k, err := s.webKeyFor(ctx, "")
	if err != nil || k.fp == has {
		return
	}
	if err := s.Hosts.SetWebKey(ctx, node, k.fp); err != nil {
		s.Log.Warn("the node does not have this web UI's new key yet", "node", node, "err", err)
		return
	}
	s.Log.Info("the node has this web UI's new key", "node", node)
}

func (s *Server) registerWebKeyRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/nodes/key", s.handleWebKey)
	mux.HandleFunc("POST /api/v1/nodes/key/replace", s.handleReplaceWebKey)
	mux.HandleFunc("DELETE /api/v1/nodes/key/previous", s.handleEndWebKey)
	mux.HandleFunc("POST /api/v1/nodes/{name}/key", s.handleNodeWebKey)
}

func (s *Server) handleWebKey(w http.ResponseWriter, r *http.Request) {
	s.keys.mu.Lock()
	defer s.keys.mu.Unlock()
	if err := s.ensureLocked(r.Context()); err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	httpx.WriteJSON(w, http.StatusOK, s.webKeyInfoLocked())
}

// handleReplaceWebKey makes a new key and gives it to the nodes that check the
// key and answer now; the others get it when they connect again.
func (s *Server) handleReplaceWebKey(w http.ResponseWriter, r *http.Request) {
	if s.Hosts == nil {
		httpx.WriteError(w, http.StatusNotImplemented, "nodes are not available")
		return
	}
	ctx := r.Context()
	out, status, err := func() (api.WebKey, int, error) {
		s.keys.mu.Lock()
		defer s.keys.mu.Unlock()
		if err := s.ensureLocked(ctx); err != nil {
			return api.WebKey{}, http.StatusInternalServerError, err
		}
		if s.keys.prev != nil {
			return api.WebKey{}, http.StatusConflict, errors.New("the key before this one is still accepted: end it first")
		}
		k, err := newWebKey(s.Now())
		if err != nil {
			return api.WebKey{}, http.StatusInternalServerError, err
		}
		old := s.keys.stored.Current
		if err := s.saveLocked(ctx, webKeyPair{Current: k, Previous: &old}); err != nil {
			return api.WebKey{}, http.StatusInternalServerError, err
		}
		return s.webKeyInfoLocked(), 0, nil
	}()
	if err != nil {
		httpx.WriteError(w, status, err.Error())
		return
	}
	s.audit(r, "node.key.replace", "")
	out.Updated, out.Failed = []string{}, map[string]string{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, h := range s.Hosts.Hosts(ctx) {
		if h.Error == "" && h.WebKey == "" {
			continue // does not check
		}
		if h.Error != "" {
			if h.Connects {
				out.Failed[h.Name] = h.Error
			}
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := s.Hosts.SetWebKey(ctx, h.Name, out.Fingerprint)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				out.Failed[h.Name] = err.Error()
				return
			}
			out.Updated = append(out.Updated, h.Name)
		}()
	}
	wg.Wait()
	httpx.WriteJSON(w, http.StatusOK, out)
}

// handleEndWebKey stops accepting the key before the current one.
func (s *Server) handleEndWebKey(w http.ResponseWriter, r *http.Request) {
	s.keys.mu.Lock()
	defer s.keys.mu.Unlock()
	if err := s.ensureLocked(r.Context()); err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if s.keys.prev == nil {
		httpx.WriteError(w, http.StatusNotFound, "there is no key before this one")
		return
	}
	if err := s.saveLocked(r.Context(), webKeyPair{Current: s.keys.stored.Current}); err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.audit(r, "node.key.end", "")
	w.WriteHeader(http.StatusNoContent)
}

// handleNodeWebKey makes one node check the current key: one that did not
// check so far, or that has the key before.
func (s *Server) handleNodeWebKey(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if s.Hosts == nil {
		httpx.WriteError(w, http.StatusNotFound, "no host "+name)
		return
	}
	k, err := s.webKeyFor(r.Context(), "")
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := s.Hosts.SetWebKey(r.Context(), name, k.fp); err != nil {
		if agent.IsStatus(err, http.StatusNotFound) {
			err = &agent.APIError{Status: http.StatusConflict, Message: "node " + name + " is not there or has a version before 0.26"}
		}
		s.agentError(w, err)
		return
	}
	s.audit(r, "node.key", name)
	w.WriteHeader(http.StatusNoContent)
}
