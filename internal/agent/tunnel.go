package agent

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/shuricksumy/trapdoor/internal/wsconn"
)

// The web UI's end of a node that connects by itself (connect.go is the
// node's). The node opens one connection to the web UI; inside it the web UI
// is the TLS client and the node the server, as when the web UI
// connects to the node: the certificate is pinned and every request carries
// the agent token. HTTP/2 carries many requests over the one connection.
//
// A node that knows the web UI's key (webkey.go) checks it in that TLS before it
// sends anything, so a proxy in between, or someone with a false certificate,
// learns no secret. Without the key the node's first message, which has its
// tokens, is protected by the HTTPS outside only.

// ErrNotConnected is the answer of a node that has no connection now.
var ErrNotConnected = errors.New("the node is not connected to this web UI")

// Close codes for the node: why the web UI ended its connection.
const (
	closeRemoved  = 4001 // removed in the web UI: do not come back
	closeReplaced = 4002 // the same node connected again
	closeFailed   = 4003 // the node did not prove what it said
)

// tunnelPing finds dead connections and keeps proxies from ending idle ones.
var tunnelPing = &http.HTTP2Config{SendPingTimeout: 20 * time.Second, PingTimeout: 15 * time.Second, WriteByteTimeout: 30 * time.Second}

// Link is one connection of a node.
type Link struct {
	conn *wsconn.Conn
	tr   *http.Transport
	done chan struct{}
	once sync.Once
	peer string
	// used: the node was accepted. Before that only Fail closes the
	// connection, so the node learns why it was not.
	used atomic.Bool
}

// NewLink uses conn for requests to the agent with this fingerprint.
func NewLink(conn *wsconn.Conn, fingerprint string) *Link {
	l := &Link{conn: conn, done: make(chan struct{})}
	first := make(chan net.Conn, 1)
	first <- &linkConn{Conn: conn, l: l}
	l.tr = &http.Transport{
		// There is one connection; when it is gone, the node makes a new one.
		DialContext: func(context.Context, string, string) (net.Conn, error) {
			select {
			case c := <-first:
				return c, nil
			default:
				return nil, ErrNotConnected
			}
		},
		TLSClientConfig:     pinnedSelfSignedTLS(fingerprint),
		TLSHandshakeTimeout: 10 * time.Second,
		Protocols:           new(http.Protocols),
		HTTP2:               tunnelPing,
	}
	l.tr.Protocols.SetHTTP2(true)
	return l
}

// NewKeyLink starts TLS on conn with the web UI's own certificate, which the
// node checks. The node then says who it is on the returned connection.
func NewKeyLink(ctx context.Context, conn *wsconn.Conn, cert tls.Certificate) (*Link, net.Conn, error) {
	l := &Link{conn: conn, done: make(chan struct{})}
	inner := tls.Client(&linkConn{Conn: conn, l: l}, selfSignedPeerTLS(cert))
	if err := inner.HandshakeContext(ctx); err != nil {
		return nil, nil, err
	}
	l.peer = Fingerprint(inner.ConnectionState().PeerCertificates[0].Raw)
	first := make(chan net.Conn, 1)
	first <- inner
	l.tr = &http.Transport{
		DialTLSContext: func(context.Context, string, string) (net.Conn, error) {
			select {
			case c := <-first:
				return c, nil
			default:
				return nil, ErrNotConnected
			}
		},
		Protocols: new(http.Protocols),
		HTTP2:     tunnelPing,
	}
	l.tr.Protocols.SetHTTP2(true)
	return l, inner, nil
}

// Peer is the fingerprint of the node's certificate (NewKeyLink only).
func (l *Link) Peer() string { return l.peer }

func (l *Link) ended() { l.once.Do(func() { close(l.done) }) }

// Done is closed when the connection has ended.
func (l *Link) Done() <-chan struct{} { return l.done }

// Client returns a client that uses this connection only.
func (l *Link) Client(token string, timeout time.Duration) *Client {
	return newTransportClient(l.tr, token, timeout)
}

func (l *Link) close(code int, reason string) {
	_ = l.conn.CloseWith(code, reason)
	l.ended()
	l.tr.CloseIdleConnections()
}

// Fail ends a connection that was not accepted.
func (l *Link) Fail(reason string) { l.close(closeFailed, reason) }

// linkConn tells the Link when the HTTP/2 connection on it was closed.
type linkConn struct {
	net.Conn
	l *Link
}

func (c *linkConn) Close() error {
	defer c.l.ended()
	if !c.l.used.Load() {
		return nil
	}
	return c.Conn.Close()
}

// Tunnel is a node that connects by itself: its current Link, or none.
type Tunnel struct {
	mu    sync.Mutex
	link  *Link
	since time.Time // connected since
	last  time.Time // last seen; zero: not since this web UI started
}

// Client returns a client that uses whatever connection the node has.
func (t *Tunnel) Client(token string, timeout time.Duration) *Client {
	return newTransportClient(t, token, timeout)
}

// RoundTrip sends r over the current connection.
func (t *Tunnel) RoundTrip(r *http.Request) (*http.Response, error) {
	t.mu.Lock()
	l := t.link
	t.mu.Unlock()
	if l == nil {
		if r.Body != nil {
			_ = r.Body.Close()
		}
		return nil, ErrNotConnected
	}
	return l.tr.RoundTrip(r)
}

// Set makes l the node's connection and ends the one before.
func (t *Tunnel) Set(l *Link, now time.Time) {
	l.used.Store(true)
	select {
	case <-l.done: // it ended between the check and now
		_ = l.conn.Close()
	default:
	}
	t.mu.Lock()
	old := t.link
	t.link, t.since, t.last = l, now, now
	t.mu.Unlock()
	if old != nil {
		old.close(closeReplaced, "the node connected again")
	}
}

// Lost forgets l after it ended; false when it was not the current one.
func (t *Tunnel) Lost(l *Link, now time.Time) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.link != l {
		return false
	}
	t.link, t.last = nil, now
	return true
}

// Remove ends the connection for good: the node does not come back by itself.
func (t *Tunnel) Remove() {
	t.mu.Lock()
	l := t.link
	t.link = nil
	t.mu.Unlock()
	if l != nil {
		l.close(closeRemoved, "this node was removed in the web UI")
	}
}

// State: connected since, or (since zero) last seen.
func (t *Tunnel) State() (since, last time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.link == nil {
		return time.Time{}, t.last
	}
	return t.since, t.last
}

func newTransportClient(rt http.RoundTripper, token string, timeout time.Duration) *Client {
	c := NewClient("https://node", token, timeout)
	c.http.Transport, c.slow.Transport = rt, rt
	return c
}
