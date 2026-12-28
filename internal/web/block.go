package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/shuricksumy/trapdoor/internal/agent"
	"github.com/shuricksumy/trapdoor/internal/api"
	"github.com/shuricksumy/trapdoor/internal/httpx"
	"github.com/shuricksumy/trapdoor/internal/store"
)

// Blocking a lost device: every connection on it is revoked (OpenVPN) or
// disabled (WireGuard, AmneziaWG). Nothing is stored about the device: it is
// blocked while all its connections are, and each is unblocked on its own.

const blockTimeout = 30 * time.Second

// BlockResult is what became of one connection.
type BlockResult struct {
	store.ClientKey
	Label   string `json:"label,omitempty"`
	Blocked bool   `json:"blocked"`
	Already bool   `json:"already,omitempty"` // it was blocked before
	// Error: why it is not blocked, or, with Blocked, why it may still be
	// connected for a while.
	Error string `json:"error,omitempty"`
}

func (s *Server) handleBlockDevice(w http.ResponseWriter, r *http.Request) {
	d, ok := s.device(w, r)
	if !ok {
		return
	}
	// Closing the browser must not leave a lost device half blocked.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), blockTimeout)
	defer cancel()
	page, err := s.ownersPage(ctx)
	if err != nil {
		s.agentError(w, err)
		return
	}
	types := map[string]OwnedServer{}
	for _, sv := range page.Servers {
		types[sv.ID] = sv
	}
	var list []OwnedClient
	for _, v := range page.Devices {
		if v.ID == d.ID {
			for _, c := range v.Clients {
				if c.State != clientMissing {
					list = append(list, c)
				}
			}
		}
	}
	if len(list) == 0 {
		httpx.WriteError(w, http.StatusConflict, "the device has no connections to block")
		return
	}
	out := make([]BlockResult, len(list))
	var wg sync.WaitGroup
	for i, c := range list {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sv, known := types[c.Server]
			out[i] = s.block(ctx, c, sv, known)
		}()
	}
	wg.Wait()
	blocked := 0
	for i, x := range out {
		if !x.Blocked {
			continue
		}
		blocked++
		if !x.Already {
			sr := r.Clone(r.Context())
			sr.SetPathValue("server", x.Server)
			action := "peer.disable"
			if types[list[i].Server].Type == api.TypeOpenVPN {
				action = "cert.revoke"
			}
			s.audit(sr, action, x.Name)
		}
	}
	s.audit(r, "device.block", fmt.Sprintf("%s (%d of %d connections)", d.Name, blocked, len(out)))
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"results": out})
}

func (s *Server) block(ctx context.Context, c OwnedClient, sv OwnedServer, known bool) BlockResult {
	res := BlockResult{ClientKey: c.ClientKey, Label: c.Label, Already: c.State == clientOff}
	if !known {
		res.Error = "its node does not answer"
		return res
	}
	a := s.Agent.Server(c.Server)
	if sv.Type != api.TypeOpenVPN {
		if !res.Already {
			off := true
			if _, err := a.UpdatePeer(ctx, c.Name, api.PeerUpdate{Disabled: &off}); err != nil {
				res.Error = agentMessage(err)
				return res
			}
		}
		res.Blocked = true
		return res
	}
	if res.Already {
		// Emergency access lets a revoked client in.
		em, err := a.Emergency(ctx)
		if err == nil && em.Active != nil && em.Active.Client == c.Name {
			err = a.EndEmergency(ctx)
		}
		var ae *agent.APIError
		if err != nil && (!errors.As(err, &ae) || ae.Status != http.StatusNotFound) { // 404: an agent without it
			res.Error = "emergency access: " + agentMessage(err)
			return res
		}
	} else if _, err := a.RevokeCert(ctx, c.Name); err != nil {
		res.Error = agentMessage(err)
		return res
	}
	res.Blocked = true
	if sv.Stopped {
		return res
	}
	// Revoking disconnects as well as it can, without saying when it cannot.
	if _, err := a.KillName(ctx, c.Name); err != nil {
		res.Error = agentMessage(err)
	}
	return res
}

// agentMessage is err for people: the agent's words when it answered.
func agentMessage(err error) string {
	var ae *agent.APIError
	if errors.As(err, &ae) {
		return ae.Message
	}
	return err.Error()
}
