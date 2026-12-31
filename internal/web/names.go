package web

import (
	"context"

	"github.com/shuricksumy/trapdoor/internal/api"
)

// Names of the clients of a server.

// clientNames are the server's clients (OpenVPN: valid certificates;
// WireGuard: peers).
func (s *Server) clientNames(ctx context.Context, c AgentClient) []string {
	var out []string
	if peers, err := c.Peers(ctx); err == nil {
		for _, p := range peers {
			out = append(out, p.Name)
		}
		return out
	}
	if certs, err := c.ListCerts(ctx); err == nil {
		for _, cert := range certs {
			if cert.Current && cert.Status != "revoked" {
				out = append(out, cert.Name)
			}
		}
	}
	return out
}

// serverNames: the server's name and its clients' display names
// ("server" → name, "server/client" → name).
func (s *Server) serverNames(ctx context.Context, server string) map[string]string {
	out := map[string]string{}
	if s.Agent == nil {
		return out
	}
	if info, err := s.Agent.Info(ctx); err == nil {
		for _, srv := range info.Servers {
			if srv.ID == server {
				out[server] = srv.Name
			}
		}
	}
	for login, name := range s.displayNames(ctx, server, "") {
		out[server+"/"+login] = name
	}
	return out
}

// displayNames: the display names of a server's clients (login → name), from
// the OpenVPN certificates or the WireGuard / AmneziaWG peers. typ may be ""
// when unknown: both are tried.
func (s *Server) displayNames(ctx context.Context, server, typ string) map[string]string {
	out := map[string]string{}
	b := s.Agent.Server(server)
	if typ == "" || typ == api.TypeOpenVPN {
		if certs, err := b.ListCerts(ctx); err == nil {
			for _, c := range certs {
				if c.Notes != "" && c.Current {
					out[c.Name] = c.Notes
				}
			}
			return out
		}
	}
	if typ != api.TypeOpenVPN {
		if peers, err := b.Peers(ctx); err == nil {
			for _, p := range peers {
				if p.Notes != "" {
					out[p.Name] = p.Notes
				}
			}
		}
	}
	return out
}
