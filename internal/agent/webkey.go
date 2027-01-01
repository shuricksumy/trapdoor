package agent

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sync"

	"github.com/shuricksumy/trapdoor/internal/api"
	"github.com/shuricksumy/trapdoor/internal/httpx"
)

// The web UI has a key of its own (web/webkey.go). A node that has its
// fingerprint (TD_JOIN_FINGERPRINT, or given by the web UI later) checks it
// before it sends its tokens, so it does not depend on the HTTPS certificate
// in front of the web UI.

// WebKeyHeader: the node names the key it expects, the web UI answers that it
// can prove one. It is not a secret.
const WebKeyHeader = "X-Trapdoor-Web-Key"

// ErrWrongWebKey: whoever answered is not the web UI this node belongs to.
var ErrWrongWebKey = errors.New("what answered does not have the web UI's key, so nothing was sent to it: " +
	"compare TD_JOIN_FINGERPRINT with Nodes in the web UI; if it is the same, something in between pretends to be the web UI")

// WebKey is the fingerprint of the web UI's key that this node expects.
type WebKey struct {
	path string
	env  string // TD_JOIN_FINGERPRINT
	mu   sync.Mutex
	fp   string
}

// webKeyFile remembers a key the web UI gave this node. It counts as long as
// the setting is the one from then: a changed setting wins.
type webKeyFile struct {
	Setting     string `json:"setting"`
	Fingerprint string `json:"fingerprint"`
}

// LoadWebKey reads the key given by the web UI from path; env is the setting.
func LoadWebKey(path, env string) (*WebKey, error) {
	k := &WebKey{path: path, env: env, fp: env}
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return k, nil
	}
	if err != nil {
		return nil, err
	}
	var f webKeyFile
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if f.Setting == env {
		if k.fp, err = NormalizeFingerprint(f.Fingerprint); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
	}
	return k, nil
}

// Fingerprint is the expected key; "" when this node does not check.
func (k *WebKey) Fingerprint() string {
	if k == nil {
		return ""
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.fp
}

// Set changes the expected key from the next connection on.
func (k *WebKey) Set(fp string) error {
	fp, err := NormalizeFingerprint(fp)
	if err != nil {
		return err
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	b, _ := json.Marshal(webKeyFile{Setting: k.env, Fingerprint: fp})
	tmp, err := os.CreateTemp(filepath.Dir(k.path), ".trapdoor-web-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	_, err = tmp.Write(append(b, '\n'))
	if err := errors.Join(err, tmp.Sync(), tmp.Close()); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), k.path); err != nil {
		return err
	}
	k.fp = fp
	return nil
}

// SetWebKey lets the web UI read and change the key this node expects.
func (h *Host) SetWebKey(k *WebKey) { h.webKey = k }

func (h *Host) handleWebKey(w http.ResponseWriter, r *http.Request) {
	if h.webKey == nil {
		httpx.WriteError(w, http.StatusConflict, "this node does not join a web UI by itself (TD_JOIN_URL), so there is nothing to check")
		return
	}
	var req api.NodeWebKey
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&req); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	if _, err := NormalizeFingerprint(req.Fingerprint); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := h.webKey.Set(req.Fingerprint); err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	h.log.Info("this node checks the web UI's key from the next connection on", "fingerprint", h.webKey.Fingerprint())
	w.WriteHeader(http.StatusNoContent)
}

// SetWebKey tells the node which key of the web UI to expect.
func (c *Client) SetWebKey(ctx context.Context, fingerprint string) error {
	return c.doJSON(ctx, http.MethodPut, "/v1/web-key", api.NodeWebKey{Fingerprint: fingerprint}, nil)
}

// selfSignedPeerTLS is the web UI's side: it shows its own certificate and
// takes the node's as it is. Which node it is, is checked right after, when
// the node has said so: see connectNode in the web part.
func selfSignedPeerTLS(cert tls.Certificate) *tls.Config {
	return &tls.Config{
		MinVersion:         tls.VersionTLS13,
		Certificates:       []tls.Certificate{cert},
		NextProtos:         []string{"h2"},
		InsecureSkipVerify: true, // #nosec G402 -- self-signed; the fingerprint is compared after the handshake
	}
}

// selfSignedOuterTLS is for the HTTPS outside when the node checks the web
// UI's key inside: that certificate proves nothing more, and a self-signed one
// will do.
func selfSignedOuterTLS() *tls.Config {
	return &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: true} // #nosec G402 -- the key inside is checked before anything is sent
}

// innerTLS is the node's side. With a key only the web UI that has it gets
// through the handshake.
func innerTLS(cert tls.Certificate, webKey string) *tls.Config {
	c := &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS13, NextProtos: []string{"h2"}}
	if webKey != "" {
		c.ClientAuth = tls.RequireAnyClientCert
		c.SessionTicketsDisabled = true
		c.VerifyConnection = func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) == 0 || Fingerprint(cs.PeerCertificates[0].Raw) != webKey {
				return ErrWrongWebKey
			}
			return nil
		}
	}
	return c
}
