package agent

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/shuricksumy/trapdoor/internal/api"
	"github.com/shuricksumy/trapdoor/internal/version"
	"github.com/shuricksumy/trapdoor/internal/wsconn"
)

// A node without an address of its own (TD_JOIN_URL without TD_NODE_URL)
// connects to the web UI and keeps the connection open; the web UI's requests
// come back through it (tunnel.go). Nothing on the node has to be open.
//
// On the connection: one line of JSON from the node (api.JoinRequest without
// a URL), one from the web UI (api.ConnectAnswer), then TLS with the node as
// the server. With the web UI's key (webkey.go) the TLS comes first and both
// lines are inside it.

// Waits between attempts; tests shorten them.
var (
	connectRetryMin = 2 * time.Second
	connectRetryMax = time.Minute
	connectRefused  = 5 * time.Minute // a refusal changes only when an admin acts
	connectStable   = time.Minute     // connected this long: start again with the short wait
)

const maxHello = 8 << 10

// WriteLine sends v as one line of JSON.
func WriteLine(w io.Writer, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = w.Write(append(b, '\n'))
	return err
}

// ReadLine reads one line of JSON and nothing after it.
func ReadLine(r io.Reader, v any) error {
	var line []byte
	b := make([]byte, 1)
	for {
		if _, err := io.ReadFull(r, b); err != nil {
			return err
		}
		if b[0] == '\n' {
			return json.NewDecoder(bytes.NewReader(line)).Decode(v)
		}
		if line = append(line, b[0]); len(line) > maxHello {
			return errors.New("the first message is too long")
		}
	}
}

// Connect keeps this node connected to the web UI at joinURL and serves h to
// it, until ctx ends or the node is removed in the web UI. key (may be nil) is
// the web UI's key to check first.
func Connect(ctx context.Context, log *slog.Logger, joinURL string, req api.JoinRequest, cert tls.Certificate, key *WebKey, h http.Handler) {
	wait, failures := connectRetryMin, 0
	for {
		start := time.Now()
		err := connectOnce(ctx, log, joinURL, req, cert, key.Fingerprint(), h)
		if ctx.Err() != nil {
			return
		}
		var (
			ce *wsconn.CloseError
			je *JoinError
		)
		if errors.As(err, &ce) && ce.Code == closeRemoved {
			log.Warn("this node was removed in the web UI; restart the agent to join again", "url", joinURL)
			return
		}
		if time.Since(start) >= connectStable {
			wait, failures = connectRetryMin, 0
		}
		failures++
		pause := wait
		switch {
		case errors.As(err, &je) && je.Status < 500:
			pause = connectRefused
			log.Error("the web UI refused this node; create a new join token", "url", joinURL, "err", je.Message, "retry", pause)
		case failures == 1 || failures%30 == 0:
			log.Warn("not connected to the web UI, trying again", "url", joinURL, "err", err)
		}
		if wait *= 2; wait > connectRetryMax {
			wait = connectRetryMax
		}
		// Spread, so many nodes do not come back in the same second.
		pause += rand.N(pause/4 + 1) // #nosec G404 -- no secret
		select {
		case <-ctx.Done():
			return
		case <-time.After(pause):
		}
	}
}

// session is an open connection on which the web UI has accepted this node.
type session struct {
	conn  *wsconn.Conn
	inner *tls.Conn
	l     *oneListener
}

// openWeb connects to the web UI, checks its key (webKey != "") and says who
// this node is.
func openWeb(ctx context.Context, joinURL string, req api.JoinRequest, cert tls.Certificate, webKey string) (_ *session, err error) {
	header := http.Header{"User-Agent": {"trapdoor/" + version.Version}}
	var outer *tls.Config
	if webKey != "" {
		header.Set(WebKeyHeader, webKey)
		outer = selfSignedOuterTLS()
	}
	dctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	conn, answer, err := wsconn.Dial(dctx, strings.TrimRight(joinURL, "/")+"/api/v1/nodes/connect", header, outer)
	cancel()
	if err != nil {
		var se *wsconn.StatusError
		if errors.As(err, &se) && se.Status < 500 {
			return nil, fmt.Errorf("%w: a proxy or login page in front of the web UI must let /api/v1/nodes/connect through, and the web UI must be 0.25 or newer", err)
		}
		return nil, err
	}
	defer func() {
		if err != nil {
			_ = conn.Close()
		}
	}()
	if webKey != "" && answer.Get(WebKeyHeader) == "" {
		return nil, errors.New("the web UI cannot prove its key (TD_JOIN_FINGERPRINT): it must be 0.26 or newer; nothing was sent to it")
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Now()) })
	_ = conn.SetDeadline(time.Now().Add(30 * time.Second))

	l := &oneListener{conn: make(chan net.Conn, 1), addr: conn.LocalAddr(), ended: make(chan struct{})}
	inner := tls.Server(&servedConn{Conn: conn, l: l}, innerTLS(cert, webKey))
	var line io.ReadWriter = conn
	if webKey != "" {
		// Nothing about this node is said before the web UI has proved its key.
		if err := inner.HandshakeContext(ctx); err != nil {
			return nil, err
		}
		line = inner
	}
	if err := WriteLine(line, req); err != nil {
		return nil, err
	}
	var ans api.ConnectAnswer
	if err := ReadLine(line, &ans); err != nil {
		return nil, err
	}
	if ans.Status != http.StatusOK {
		return nil, &JoinError{Status: ans.Status, Message: ans.Error}
	}
	if !stop() {
		return nil, ctx.Err()
	}
	_ = conn.SetDeadline(time.Time{})
	return &session{conn: conn, inner: inner, l: l}, nil
}

func connectOnce(ctx context.Context, log *slog.Logger, joinURL string, req api.JoinRequest, cert tls.Certificate, webKey string, h http.Handler) error {
	s, err := openWeb(ctx, joinURL, req, cert, webKey)
	if err != nil {
		return err
	}
	conn, inner, l := s.conn, s.inner, s.l
	defer func() { _ = conn.Close() }()
	log.Info("connected to the web UI", "url", joinURL, "node", req.Name, "key_checked", webKey != "")

	hctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	err = inner.HandshakeContext(hctx) // done already when the key was checked
	cancel()
	if err != nil {
		// The web UI did not like the certificate; its close says why.
		_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
		var ce *wsconn.CloseError
		if _, rerr := io.Copy(io.Discard, conn); errors.As(rerr, &ce) {
			return ce
		}
		return err
	}
	l.conn <- inner
	srv := &http.Server{
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
		HTTP2:             tunnelPing,
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelDebug),
	}
	down := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(down)
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(sctx)
	})
	_ = srv.Serve(l)
	if !stop() {
		<-down // answers what it has begun
	}
	return l.err()
}

// oneListener hands out one connection and ends with it.
type oneListener struct {
	conn  chan net.Conn
	addr  net.Addr
	ended chan struct{}
	once  sync.Once
	mu    sync.Mutex
	cause error
}

func (l *oneListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conn:
		return c, nil
	default:
	}
	<-l.ended
	return nil, net.ErrClosed
}

func (l *oneListener) Close() error   { l.once.Do(func() { close(l.ended) }); return nil }
func (l *oneListener) Addr() net.Addr { return l.addr }

func (l *oneListener) err() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.cause == nil || l.cause == io.EOF {
		return errors.New("the connection ended")
	}
	return l.cause
}

// servedConn remembers why reading ended and ends the listener on Close.
type servedConn struct {
	net.Conn
	l *oneListener
}

func (c *servedConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if err != nil {
		if ne, ok := err.(net.Error); !ok || !ne.Timeout() {
			c.l.mu.Lock()
			if c.l.cause == nil {
				c.l.cause = err
			}
			c.l.mu.Unlock()
		}
	}
	return n, err
}

func (c *servedConn) Close() error {
	err := c.Conn.Close()
	_ = c.l.Close()
	return err
}
