package ovpn

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/shuricksumy/trapdoor/internal/serverconf"
)

// TemplateName is the client template's file name in the OpenVPN directory.
const TemplateName = templateTxt

// addedByProfile are the options Build appends to every profile; the same
// option in the template would give clients two of them.
var addedByProfile = map[string]bool{
	"ca": true, "cert": true, "key": true, "pkcs12": true,
	"tls-auth": true, "tls-crypt": true, "tls-crypt-v2": true, "key-direction": true,
}

// CheckTemplate checks client-template.txt before it is saved. serverConf is
// the server's server.conf (may be empty): a remote port or protocol that
// does not match it is a warning, since a port forward can change it.
func CheckTemplate(raw, serverConf string) []serverconf.Problem {
	var out []serverconf.Problem
	add := func(isErr bool, format string, a ...any) {
		out = append(out, serverconf.Problem{Error: isErr, Message: fmt.Sprintf(format, a...)})
	}
	if strings.TrimSpace(raw) == "" {
		add(true, "The template is empty: every downloaded profile would be missing its settings.")
		return out
	}

	var remotes [][]string
	var proto, block string
	client, connection := false, false
	for i, l := range strings.Split(raw, "\n") {
		l = strings.TrimSpace(l)
		if block != "" { // inside <tag> … </tag>
			if strings.EqualFold(l, "</"+block+">") {
				block = ""
			}
			continue
		}
		if l == "" || l[0] == '#' || l[0] == ';' {
			continue
		}
		if strings.HasPrefix(l, "<") && strings.HasSuffix(l, ">") && !strings.HasPrefix(l, "</") {
			block = strings.ToLower(strings.Trim(l, "<>"))
			switch {
			case block == "connection":
				connection = true
			case addedByProfile[block]:
				add(true, "Line %d: <%s> is added to every profile by trapdoor; remove it from the template.", i+1, block)
			}
			continue
		}
		f := strings.Fields(l)
		opt := strings.ToLower(f[0])
		switch {
		case opt == "client" || opt == "pull":
			client = true
		case opt == "remote":
			if len(f) < 2 {
				add(true, "Line %d: remote needs a host name or address.", i+1)
				continue
			}
			if len(f) >= 3 {
				if p, err := strconv.Atoi(f[2]); err != nil || p < 1 || p > 65535 {
					add(true, "Line %d: %q is not a port.", i+1, f[2])
					continue
				}
			}
			remotes = append(remotes, f)
		case opt == "proto" && len(f) >= 2:
			proto = strings.ToLower(f[1])
		case addedByProfile[opt]:
			add(true, "Line %d: %s is added to every profile by trapdoor; remove it from the template.", i+1, opt)
		}
	}
	if block != "" {
		add(true, "<%s> is not closed with </%s>.", block, block)
	}
	if len(remotes) == 0 && !connection {
		add(true, "There is no remote line: clients would not know where to connect.")
	}
	if !client {
		add(false, "There is no client line: most OpenVPN clients need it to pull their settings from the server.")
	}

	if strings.TrimSpace(serverConf) == "" {
		return out
	}
	st := serverconf.Parse(serverConf)
	if len(st.Sockets) == 0 && st.Port > 0 {
		for _, r := range remotes {
			if len(r) >= 3 && r[2] != strconv.Itoa(st.Port) {
				add(false, "remote %s uses port %s but the server listens on %d. Fine if a port forward maps it; otherwise clients cannot connect.", r[1], r[2], st.Port)
			}
		}
	}
	if proto != "" && st.Proto != "" && st.Proto != serverconf.ProtoUDPTCP && len(st.Sockets) == 0 &&
		strings.HasPrefix(proto, "tcp") != strings.HasPrefix(st.Proto, "tcp") {
		add(false, "The template uses %s but the server listens on %s.", proto, st.Proto)
	}
	return out
}
