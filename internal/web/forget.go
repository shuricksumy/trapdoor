package web

import (
	"context"

	"github.com/shuricksumy/trapdoor/internal/store"
)

// forgetClient drops what was set for a deleted client (email address, note,
// messages, whom it belongs to, limits), or a new one with its name would get
// it. The client is gone already, so a failure is only logged.
func (s *Server) forgetClient(ctx context.Context, server, name string) {
	ctx = context.WithoutCancel(ctx)
	err := s.Stats.DB.ForgetClient(ctx, store.ClientKey{Server: server, Name: name})
	if err == nil {
		err = s.forgetLimits(ctx, server, name)
	}
	if err == nil {
		err = s.forgetInScripts(ctx, server, name)
	}
	if err != nil {
		s.Log.Error("settings of a deleted client not removed", "server", server, "name", name, "err", err)
	}
}

// forgetServer is forgetClient for a removed server and all its clients.
func (s *Server) forgetServer(ctx context.Context, server string) {
	ctx = context.WithoutCancel(ctx)
	err := s.Stats.DB.ForgetServer(ctx, server)
	if err == nil {
		err = s.forgetLimits(ctx, server, "")
	}
	if err == nil {
		err = s.forgetInScripts(ctx, server, "")
	}
	if err != nil {
		s.Log.Error("settings of a removed server not removed", "server", server, "err", err)
	}
}

// forgetLimits drops a client's limits, or (name "") a server's.
func (s *Server) forgetLimits(ctx context.Context, server, name string) error {
	s.limitsMu.Lock()
	defer s.limitsMu.Unlock()
	all, err := s.loadLimits(ctx)
	if err != nil {
		return err
	}
	sl := all[server]
	if sl == nil {
		return nil
	}
	if name == "" {
		delete(all, server)
	} else if sl.Clients[name] == nil {
		return nil
	} else {
		delete(sl.Clients, name)
	}
	return s.Stats.DB.SetSetting(ctx, settingLimits, all)
}
