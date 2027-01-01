// Package wsconn carries a byte stream over a WebSocket (RFC 6455), so a
// connection passes reverse proxies that only let WebSockets through. Only
// what that needs: binary frames, ping/pong and close, no extensions.
package wsconn

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha1" // #nosec G505 -- the handshake of RFC 6455 is defined with it
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptrace"
	"strings"
	"sync"
	"time"
)

const (
	opContinuation = 0x0
	opBinary       = 0x2
	opClose        = 0x8
	opPing         = 0x9
	opPong         = 0xA

	maxControl = 125
	maxChunk   = 32 << 10 // payload of one frame we send

	// StatusNormal and StatusPolicy are close codes of RFC 6455.
	StatusNormal = 1000
	StatusPolicy = 1008
)

// CloseError is the other side's close frame, when it was not a normal end.
type CloseError struct {
	Code   int
	Reason string
}

func (e *CloseError) Error() string {
	return fmt.Sprintf("closed by the other side: %s (%d)", e.Reason, e.Code)
}

// StatusError is an answer to Dial that was not the switch to WebSocket.
type StatusError struct {
	Status   int
	Location string // of a redirect
}

func (e *StatusError) Error() string {
	if e.Location != "" {
		return fmt.Sprintf("HTTP %d, redirect to %s", e.Status, e.Location)
	}
	return fmt.Sprintf("HTTP %d", e.Status)
}

// Conn is a net.Conn over a WebSocket.
type Conn struct {
	net.Conn // addresses and deadlines
	w        io.Writer
	br       *bufio.Reader
	client   bool // we dialed: our frames are masked, theirs are not

	// The reader's state: the data frame being read.
	left    uint64
	mask    [4]byte
	maskPos int
	readErr error

	wmu    sync.Mutex // one frame at a time
	closed bool

	once     sync.Once
	closeErr error
}

var _ net.Conn = (*Conn)(nil)

func accept(key string) string {
	sum := sha1.Sum([]byte(key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11")) // #nosec G401 -- RFC 6455
	return base64.StdEncoding.EncodeToString(sum[:])
}

func hasToken(h http.Header, name, token string) bool {
	for _, v := range h.Values(name) {
		for _, p := range strings.Split(v, ",") {
			if strings.EqualFold(strings.TrimSpace(p), token) {
				return true
			}
		}
	}
	return false
}

// Dial opens a WebSocket at an http(s) URL. ctx bounds the handshake only.
// header is sent with the request; the answer's header is returned. tlsConf is
// for https (nil: the usual check of the certificate).
func Dial(ctx context.Context, url string, header http.Header, tlsConf *tls.Config) (*Conn, http.Header, error) {
	var raw net.Conn
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{GotConn: func(i httptrace.GotConnInfo) { raw = i.Conn }})
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, nil, err
	}
	nonce := make([]byte, 16)
	if _, err := rand.Read(nonce); err != nil {
		return nil, nil, err
	}
	key := base64.StdEncoding.EncodeToString(nonce)
	maps.Copy(req.Header, header)
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", "websocket")
	req.Header.Set("Sec-WebSocket-Version", "13")
	req.Header.Set("Sec-WebSocket-Key", key)
	// A transport of its own: this connection is never shared or reused.
	tr := http.DefaultTransport.(*http.Transport).Clone()
	if tlsConf != nil {
		tr.TLSClientConfig = tlsConf
	}
	resp, err := tr.RoundTrip(req)
	if err != nil {
		tr.CloseIdleConnections()
		return nil, nil, err
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		_ = resp.Body.Close()
		tr.CloseIdleConnections()
		return nil, nil, &StatusError{Status: resp.StatusCode, Location: resp.Header.Get("Location")}
	}
	rw, ok := resp.Body.(io.ReadWriteCloser)
	if !ok || raw == nil || !hasToken(resp.Header, "Upgrade", "websocket") || resp.Header.Get("Sec-WebSocket-Accept") != accept(key) {
		_ = resp.Body.Close()
		return nil, nil, errors.New("not a WebSocket answer")
	}
	return &Conn{Conn: raw, w: rw, br: bufio.NewReader(rw), client: true}, resp.Header, nil
}

// Accept answers a WebSocket request and takes over its connection. On an
// error the answer was sent. Requests from browsers are refused: no page
// has a reason to open this. header is added to the answer.
func Accept(w http.ResponseWriter, r *http.Request, header http.Header) (*Conn, error) {
	key := r.Header.Get("Sec-WebSocket-Key")
	if b, err := base64.StdEncoding.DecodeString(key); r.Method != http.MethodGet || !hasToken(r.Header, "Connection", "upgrade") ||
		!hasToken(r.Header, "Upgrade", "websocket") || r.Header.Get("Sec-WebSocket-Version") != "13" || err != nil || len(b) != 16 {
		w.Header().Set("Upgrade", "websocket")
		http.Error(w, "a WebSocket is expected here; does a proxy in front remove the Upgrade header?", http.StatusUpgradeRequired)
		return nil, errors.New("not a WebSocket request")
	}
	if r.Header.Get("Origin") != "" {
		http.Error(w, "not for browsers", http.StatusForbidden)
		return nil, errors.New("request from a browser")
	}
	raw, buf, err := http.NewResponseController(w).Hijack()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return nil, err
	}
	_ = raw.SetDeadline(time.Now().Add(10 * time.Second))
	var extra bytes.Buffer
	_ = header.Write(&extra)
	if _, err := io.WriteString(raw, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: "+accept(key)+"\r\n"+extra.String()+"\r\n"); err != nil {
		_ = raw.Close()
		return nil, err
	}
	_ = raw.SetDeadline(time.Time{})
	return &Conn{Conn: raw, w: raw, br: buf.Reader}, nil
}

// Read returns the payload of binary frames as one stream.
func (c *Conn) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	for c.left == 0 {
		if c.readErr != nil {
			return 0, c.readErr
		}
		if err := c.nextFrame(); err != nil {
			// A deadline between frames is not the end of the stream.
			if ne, ok := err.(net.Error); !ok || !ne.Timeout() {
				c.readErr = err
			}
			return 0, err
		}
	}
	if uint64(len(p)) > c.left {
		p = p[:c.left]
	}
	n, err := c.br.Read(p)
	c.unmask(p[:n])
	c.left -= uint64(n) // #nosec G115 -- n <= len(p)
	if err == io.EOF {
		err = io.ErrUnexpectedEOF // no close frame
	}
	return n, err
}

func (c *Conn) unmask(p []byte) {
	if c.client {
		return
	}
	for i := range p {
		p[i] ^= c.mask[c.maskPos&3]
		c.maskPos++
	}
}

// nextFrame reads headers until a data frame starts; control frames are
// answered on the way.
func (c *Conn) nextFrame() error {
	// Peek, so a deadline that passes here loses nothing.
	if _, err := c.br.Peek(2); err != nil {
		return err
	}
	var h [2]byte
	if _, err := io.ReadFull(c.br, h[:]); err != nil {
		return err
	}
	fin, op, masked, n := h[0]&0x80 != 0, h[0]&0x0f, h[1]&0x80 != 0, uint64(h[1]&0x7f)
	if h[0]&0x70 != 0 {
		return errors.New("websocket: unexpected extension")
	}
	if masked == c.client {
		return errors.New("websocket: wrong masking")
	}
	switch n {
	case 126:
		var b [2]byte
		if _, err := io.ReadFull(c.br, b[:]); err != nil {
			return err
		}
		n = uint64(binary.BigEndian.Uint16(b[:]))
	case 127:
		var b [8]byte
		if _, err := io.ReadFull(c.br, b[:]); err != nil {
			return err
		}
		if n = binary.BigEndian.Uint64(b[:]); n>>63 != 0 {
			return errors.New("websocket: bad length")
		}
	}
	if masked {
		if _, err := io.ReadFull(c.br, c.mask[:]); err != nil {
			return err
		}
	}
	c.maskPos = 0
	switch op {
	case opBinary, opContinuation:
		c.left = n
		return nil
	case opClose, opPing, opPong:
		if !fin || n > maxControl {
			return errors.New("websocket: bad control frame")
		}
		b := make([]byte, n)
		if _, err := io.ReadFull(c.br, b); err != nil {
			return err
		}
		c.unmask(b)
		if op == opPing {
			return c.writeFrame(opPong, b)
		}
		if op == opClose {
			_ = c.CloseWith(StatusNormal, "")
			if len(b) >= 2 {
				if code := int(binary.BigEndian.Uint16(b)); code != StatusNormal {
					return &CloseError{Code: code, Reason: string(b[2:])}
				}
			}
			return io.EOF
		}
		return nil
	}
	return fmt.Errorf("websocket: unexpected frame type %d", op)
}

// Write sends p as binary frames.
func (c *Conn) Write(p []byte) (int, error) {
	done := 0
	for done < len(p) {
		n := min(len(p)-done, maxChunk)
		if err := c.writeFrame(opBinary, p[done:done+n]); err != nil {
			return done, err
		}
		done += n
	}
	return done, nil
}

// writeFrame sends one frame of at most maxChunk bytes.
func (c *Conn) writeFrame(op byte, p []byte) error {
	if len(p) > maxChunk {
		return errors.New("websocket: frame too long")
	}
	b := make([]byte, 0, len(p)+14)
	b = append(b, 0x80|op)
	var m byte
	if c.client {
		m = 0x80
	}
	if n := len(p); n <= maxControl {
		b = append(b, m|byte(n))
	} else {
		b = binary.BigEndian.AppendUint16(append(b, m|126), uint16(n))
	}
	if c.client {
		var mask [4]byte
		if _, err := rand.Read(mask[:]); err != nil {
			return err
		}
		b = append(b, mask[:]...)
		for i, x := range p {
			b = append(b, x^mask[i&3])
		}
	} else {
		b = append(b, p...)
	}
	c.wmu.Lock()
	defer c.wmu.Unlock()
	if c.closed {
		return net.ErrClosed
	}
	if op == opClose {
		c.closed = true
	}
	_, err := c.w.Write(b)
	return err
}

// Close ends the stream normally.
func (c *Conn) Close() error { return c.CloseWith(StatusNormal, "") }

// CloseWith ends the stream and tells the other side why.
func (c *Conn) CloseWith(code int, reason string) error {
	c.once.Do(func() {
		// Also frees a Write that is stuck on a dead connection.
		_ = c.SetWriteDeadline(time.Now().Add(2 * time.Second))
		if len(reason) > maxControl-2 {
			reason = reason[:maxControl-2]
		}
		_ = c.writeFrame(opClose, append(binary.BigEndian.AppendUint16(nil, uint16(code)), reason...)) // #nosec G115 -- a close code
		c.closeErr = c.Conn.Close()
	})
	return c.closeErr
}
