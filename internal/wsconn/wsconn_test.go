package wsconn

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

// pair returns both ends of a WebSocket through a real HTTP server.
func pair(t *testing.T, tls bool) (client, server *Conn) {
	t.Helper()
	got := make(chan *Conn, 1)
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := Accept(w, r, http.Header{"X-Answer": {"yes"}})
		if err != nil {
			t.Error(err)
		}
		got <- c
	})
	srv := httptest.NewUnstartedServer(h)
	if tls {
		srv.EnableHTTP2 = true // the handshake must still use HTTP/1.1
		srv.StartTLS()
		old := http.DefaultTransport
		http.DefaultTransport = srv.Client().Transport
		t.Cleanup(func() { http.DefaultTransport = old })
	} else {
		srv.Start()
	}
	t.Cleanup(srv.Close)
	ctx, cancel := context.WithCancel(context.Background())
	c, hdr, err := Dial(ctx, srv.URL, http.Header{"User-Agent": {"test"}}, nil)
	cancel() // bounds the handshake only
	if err != nil || hdr.Get("X-Answer") != "yes" {
		t.Fatal(hdr, err)
	}
	s := <-got
	t.Cleanup(func() { _ = c.Close(); _ = s.Close() })
	return c, s
}

func TestStream(t *testing.T) {
	for _, tls := range []bool{false, true} {
		c, s := pair(t, tls)
		data := bytes.Repeat([]byte("0123456789abcde"), 20_000) // several frames
		for _, n := range []int{1, 125, 126, 65535, 65536, len(data)} {
			for _, d := range []struct{ from, to *Conn }{{c, s}, {s, c}} {
				go func() { _, _ = d.from.Write(data[:n]) }()
				b := make([]byte, n)
				if _, err := io.ReadFull(d.to, b); err != nil || !bytes.Equal(b, data[:n]) {
					t.Fatalf("tls=%v, %d bytes: %v", tls, n, err)
				}
			}
		}
	}
}

func TestPingCloseDeadline(t *testing.T) {
	c, s := pair(t, false)
	// A deadline is not the end, and a ping in between is answered.
	_ = c.SetReadDeadline(time.Now().Add(20 * time.Millisecond))
	if _, err := c.Read(make([]byte, 1)); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("deadline: %v", err)
	}
	_ = c.SetReadDeadline(time.Time{})
	go func() { _ = s.writeFrame(opPing, []byte("hi")); _, _ = s.Write([]byte("x")) }()
	b := make([]byte, 1)
	if _, err := io.ReadFull(c, b); err != nil || b[0] != 'x' {
		t.Fatalf("after ping: %q %v", b, err)
	}
	// The reason arrives; long ones are cut.
	go func() { _ = s.CloseWith(4001, "removed"+strings.Repeat(".", 200)) }()
	var ce *CloseError
	if _, err := c.Read(b); !errors.As(err, &ce) || ce.Code != 4001 || !strings.HasPrefix(ce.Reason, "removed.") || len(ce.Reason) != 123 {
		t.Fatalf("close: %v", err)
	}
	if _, err := c.Read(b); !errors.As(err, &ce) {
		t.Errorf("read again: %v", err)
	}
	if _, err := c.Write(b); err == nil {
		t.Error("write after close")
	}

	c, s = pair(t, false)
	_ = c.Close()
	if _, err := s.Read(b); err != io.EOF {
		t.Errorf("normal end: %v", err)
	}
}

func TestBadFrames(t *testing.T) {
	for name, frame := range map[string][]byte{
		"not masked":     {0x82, 0x01, 'x'},
		"extension":      {0xC2, 0x80, 0, 0, 0, 0},
		"text":           {0x81, 0x80, 0, 0, 0, 0},
		"long ping":      {0x89, 0xFE, 0x01, 0x00, 0, 0, 0, 0},
		"endless length": {0x82, 0xFF, 0xFF, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0},
	} {
		c, s := pair(t, false)
		if _, err := c.Conn.Write(frame); err != nil {
			t.Fatal(err)
		}
		_ = s.SetReadDeadline(time.Now().Add(2 * time.Second))
		var ne net.Error
		if _, err := s.Read(make([]byte, 8)); err == nil || errors.As(err, &ne) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestHandshakeRefused(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/login" {
			http.Redirect(w, r, "https://auth.example.com/", http.StatusFound)
			return
		}
		_, _ = Accept(w, r, http.Header{"X-Answer": {"yes"}})
	}))
	t.Cleanup(srv.Close)
	var se *StatusError
	if _, _, err := Dial(context.Background(), srv.URL+"/login", nil, nil); !errors.As(err, &se) || se.Status != 302 || se.Location != "https://auth.example.com/" {
		t.Errorf("login page: %v", err)
	}
	for want, set := range map[int]map[string]string{426: {}, 403: {"Connection": "Upgrade", "Upgrade": "websocket", "Sec-WebSocket-Version": "13", "Sec-WebSocket-Key": "AAAAAAAAAAAAAAAAAAAAAA==", "Origin": "https://evil.example.com"}} {
		req, _ := http.NewRequest(http.MethodGet, srv.URL, nil)
		for k, v := range set {
			req.Header.Set(k, v)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != want {
			t.Errorf("got %d, want %d", resp.StatusCode, want)
		}
	}
}
