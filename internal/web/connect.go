package web

import (
	"context"
	"errors"
	"net"
	"net/http"
	"time"

	"github.com/shuricksumy/trapdoor/internal/agent"
	"github.com/shuricksumy/trapdoor/internal/api"
	"github.com/shuricksumy/trapdoor/internal/store"
	"github.com/shuricksumy/trapdoor/internal/wsconn"
)

// Nodes that connect by themselves: the node opens a WebSocket here, says who
// it is (the same proof as for joining) and then answers this web UI's
// requests through it. See agent/tunnel.go for what runs inside.

// maxConnecting bounds connections that have not proved who they are yet.
const maxConnecting = 128

// helloTimeout is how long a node may take to say who it is.
const helloTimeout = 10 * time.Second

func (s *Server) handleConnect(w http.ResponseWriter, r *http.Request) {
	if s.Hosts == nil {
		http.Error(w, "nodes are not available", http.StatusNotImplemented)
		return
	}
	select {
	case s.connecting <- struct{}{}:
	default:
		http.Error(w, "too many nodes are connecting, try again", http.StatusServiceUnavailable)
		return
	}
	free := func() { <-s.connecting }
	link, tunnel, name := s.connectNode(w, r)
	free()
	if link == nil {
		return
	}
	<-link.Done()
	if tunnel.Lost(link, s.Now()) {
		s.Log.Warn("node disconnected", "node", name)
	}
}

// connectNode takes the connection, checks the node and puts it to use; nil
// when it was refused.
func (s *Server) connectNode(w http.ResponseWriter, r *http.Request) (*agent.Link, *agent.Tunnel, string) {
	ip := s.clientIP(r)
	// A node that checks this web UI's key wants it proved before it says who it is.
	var key *loadedKey
	header := http.Header{}
	if want := r.Header.Get(agent.WebKeyHeader); want != "" {
		var err error
		if key, err = s.webKeyFor(r.Context(), want); err != nil {
			s.Log.Error("this web UI's key", "err", err)
			http.Error(w, "this web UI's key cannot be read", http.StatusInternalServerError)
			return nil, nil, ""
		}
		header.Set(agent.WebKeyHeader, key.fp)
	}
	conn, err := wsconn.Accept(w, r, header)
	if err != nil {
		return nil, nil, ""
	}
	_ = conn.SetDeadline(time.Now().Add(helloTimeout))
	// The request's own context ends with the hijacked connection or not at all.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 30*time.Second)
	defer cancel()
	var (
		link *agent.Link
		line net.Conn = conn
	)
	if key != nil {
		if link, line, err = agent.NewKeyLink(ctx, conn, key.cert); err != nil {
			s.Log.Warn("node connection failed", "ip", ip, "err", err)
			_ = conn.Close()
			return nil, nil, ""
		}
	}
	refuse := func(status int, msg string) (*agent.Link, *agent.Tunnel, string) {
		_ = agent.WriteLine(line, api.ConnectAnswer{Status: status, Error: msg})
		_ = conn.Close()
		return nil, nil, ""
	}
	var req api.JoinRequest
	if err := agent.ReadLine(line, &req); err != nil {
		if key != nil {
			// In TLS 1.3 the node's "no" arrives here.
			s.Log.Warn("a node did not say who it is; it may expect another key of this web UI", "ip", ip, "err", err)
		}
		return refuse(http.StatusBadRequest, "the node's first message is not readable")
	}
	adm, status, err := s.admitNode(ctx, &req, ip)
	if err != nil {
		return refuse(status, err.Error())
	}
	if link != nil && link.Peer() != req.Fingerprint {
		return refuse(http.StatusUnauthorized, "the node does not have the certificate and token it said")
	}
	if req.URL != "" {
		// It only joins: this web UI connects to it from now on.
		_ = conn.SetDeadline(time.Now().Add(30 * time.Second))
		st, err := s.join(ctx, req, adm)
		if err != nil {
			return refuse(http.StatusBadRequest, err.Error())
		}
		_ = agent.WriteLine(line, api.ConnectAnswer{Status: http.StatusOK})
		_ = conn.Close()
		go s.passWebKey(st.Name, st.WebKey)
		return nil, nil, ""
	}
	if err := agent.WriteLine(line, api.ConnectAnswer{Status: http.StatusOK}); err != nil {
		_ = conn.Close()
		return nil, nil, ""
	}
	_ = conn.SetDeadline(time.Time{})
	if link == nil {
		link = agent.NewLink(conn, req.Fingerprint)
	}
	st, tunnel, err := s.Hosts.ConnectHost(ctx, api.Host{Name: req.Name, Token: req.AgentToken, Fingerprint: req.Fingerprint}, link, adm.known)
	if err != nil {
		s.Log.Warn("node connection refused", "node", req.Name, "ip", ip, "err", err)
		link.Fail(err.Error())
		return nil, nil, ""
	}
	s.useJoinToken(ctx, adm, req.Token)
	s.Log.Info("node connected", "node", st.Name, "ip", ip, "machine", st.Machine, "version", st.Version, "checks_key", key != nil)
	go s.passWebKey(st.Name, st.WebKey)
	return link, tunnel, st.Name
}

// ConnectHost checks that the agent at the other end of link has the
// certificate and token it said, then uses link for the node. known: it was
// let in as a node that is there already, so it must still be.
func (m *MultiAgent) ConnectHost(ctx context.Context, h api.Host, link *agent.Link, known bool) (api.HostStatus, *agent.Tunnel, error) {
	cctx, cancel := context.WithTimeout(ctx, hostInfoTimeout)
	defer cancel()
	info, err := link.Client(h.Token, m.timeout).Info(cctx)
	if err != nil {
		return api.HostStatus{}, nil, errors.New("the agent did not answer with its certificate and token: " + err.Error())
	}
	m.changeMu.Lock()
	defer m.changeMu.Unlock()
	old, ok := m.host(h.Name)
	same := ok && old.fingerprint == h.Fingerprint && old.token == h.Token
	if known && !same {
		return api.HostStatus{}, nil, errors.New("this node was removed in the web UI")
	}
	tunnel := old.tunnel
	if !same || tunnel == nil {
		if err := m.db.SaveHost(ctx, store.Host{Name: h.Name, Token: h.Token, Fingerprint: h.Fingerprint}, m.now().Unix()); err != nil {
			return api.HostStatus{}, nil, err
		}
		if tunnel != nil {
			tunnel.Remove() // another agent had this name
		}
		tunnel = &agent.Tunnel{}
	}
	tunnel.Set(link, m.now())
	if !same || old.tunnel == nil {
		m.setHost(h.Name, newRemoteHost("", h.Token, h.Fingerprint, tunnel, m.timeout))
	}
	return api.HostStatus{Name: h.Name, Machine: info.Machine, Connects: true, Version: info.Version, Hostname: info.Hostname, Containers: info.Containers, WebKey: info.WebKey}, tunnel, nil
}
