package web

import (
	"cmp"
	"fmt"
	"net/http"
	"path"
	"slices"
	"strings"

	"github.com/shuricksumy/trapdoor/internal/httpx"
	"github.com/shuricksumy/trapdoor/internal/mail"
	"github.com/shuricksumy/trapdoor/internal/store"
)

// Sending a person all their connections' files by email.

// handleSendOwner emails the chosen profiles and configs in one message.
func (s *Server) handleSendOwner(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email   string            `json:"email"` // also stored; empty = the stored one
		Clients []store.ClientKey `json:"clients"`
		Note    string            `json:"note"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	bad := func(msg string) { httpx.WriteError(w, http.StatusBadRequest, msg) }
	ctx := r.Context()
	o, ok := s.owner(w, r)
	if !ok {
		return
	}
	es, err := s.emailSettings(ctx)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	to, err := oneAddress(req.Email)
	switch {
	case !es.on():
		bad("set up email first (Account → Email)")
		return
	case err != nil:
		bad(err.Error())
		return
	case to == "" && o.Email == "":
		bad("no email address for " + o.Name)
		return
	case len(req.Clients) == 0 || len(req.Clients) > maxSend:
		bad(fmt.Sprintf("choose 1 to %d connections", maxSend))
		return
	}
	to = cmp.Or(to, o.Email)

	page, err := s.ownersPage(ctx)
	if err != nil {
		s.agentError(w, err)
		return
	}
	i := slices.IndexFunc(page.Owners, func(v OwnerView) bool { return v.ID == o.ID })
	if i < 0 {
		httpx.WriteError(w, http.StatusNotFound, "no such person or place")
		return
	}
	var files []sendFile
	used := map[string]bool{}
	for _, k := range req.Clients {
		j := slices.IndexFunc(page.Owners[i].Clients, func(c OwnedClient) bool { return c.ClientKey == k })
		if j < 0 {
			bad(fmt.Sprintf("%s does not belong to %s", k.Name, o.Name))
			return
		}
		c := page.Owners[i].Clients[j]
		if c.State != clientOK || c.OwnKey {
			why := "it cannot connect"
			if c.OwnKey {
				why = "its private key is only on the device"
			}
			bad(fmt.Sprintf("%s cannot be sent: %s", k.Name, why))
			return
		}
		sv := page.Servers[slices.IndexFunc(page.Servers, func(x OwnedServer) bool { return x.ID == k.Server })]
		f, err := accessFile(ctx, s.Agent.Server(k.Server), sv.Type, k.Name)
		if err != nil {
			s.agentError(w, err)
			return
		}
		// Two servers can have a client of the same name.
		ext := path.Ext(f.Name)
		for n := 2; used[strings.ToLower(f.Name)]; n++ {
			f.Name = fmt.Sprintf("%s-%d%s", k.Name, n, ext)
		}
		used[strings.ToLower(f.Name)] = true
		files = append(files, sendFile{file: f, server: sv, label: cmp.Or(c.Label, c.Name)})
	}
	msg := ownerMail(files, req.Note)
	msg.To = []string{to}
	if err := s.sendMail(ctx, es.Config, msg); err != nil {
		httpx.WriteError(w, http.StatusBadGateway, "not sent: "+err.Error())
		return
	}
	if to != o.Email {
		o.Email = to
		_ = s.Stats.DB.UpdateOwner(ctx, o)
	}
	names := make([]string, len(req.Clients))
	for i, k := range req.Clients {
		names[i] = k.Server + "/" + k.Name
		s.profileTaken(ctx, k.Server, k.Name)
	}
	s.audit(r, "owner.send", o.Name+": "+strings.Join(names, " ")+" → "+to)
	httpx.WriteJSON(w, http.StatusOK, map[string]string{"sent_to": to})
}

type sendFile struct {
	file   mail.Attachment
	server OwnedServer
	label  string
}

// ownerMail lists each connection with what it is for, then how to set up
// each app once.
func ownerMail(files []sendFile, note string) mail.Message {
	msg := mail.Message{Subject: "Your VPN connections"}
	var b strings.Builder
	if len(files) == 1 {
		msg.Subject = "Your VPN access: " + files[0].server.Name
		b.WriteString("Hello,\n\nhere is your VPN connection:\n\n")
	} else {
		fmt.Fprintf(&b, "Hello,\n\nhere are your %d VPN connections:\n\n", len(files))
	}
	var types []string
	first := map[string]string{} // type → a file to name in its steps
	for _, f := range files {
		msg.Attachments = append(msg.Attachments, f.file)
		fmt.Fprintf(&b, "- %s: %s, %s (%s)", f.file.Name, f.label, f.server.Name, typeName(f.server.Type))
		if f.server.Purpose != "" {
			b.WriteString("\n  For: " + f.server.Purpose)
		}
		b.WriteString("\n")
		if first[f.server.Type] == "" {
			types = append(types, f.server.Type)
			first[f.server.Type] = f.file.Name
		}
	}
	for _, t := range types {
		fmt.Fprintf(&b, "\n%s\n1. Install %s.\n2. ", typeName(t), appLinks[t])
		n := 0
		for _, f := range files {
			if f.server.Type == t {
				n++
			}
		}
		if n == 1 {
			b.WriteString(openSteps(t, first[t]))
		} else {
			b.WriteString("Import each attached " + path.Ext(first[t]) + " file listed above in the app.")
		}
		b.WriteString("\n3. Connect.\n")
	}
	if n := strings.TrimSpace(note); n != "" {
		b.WriteString("\n" + n + "\n")
	}
	b.WriteString("\nThe attached files are your personal keys: keep them private, do not forward them, and delete this email once everything works.\n")
	msg.Text = b.String()
	return msg
}
