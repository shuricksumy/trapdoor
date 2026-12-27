package web

import "strings"

// linuxProfile is a client's profile for OpenVPN's systemd service on Linux
// (openvpn-client@<name>, /etc/openvpn/client/<name>.conf): where it asks for
// a login, the line names the file with it, since a service has nobody to ask.
func linuxProfile(profile []byte, name string) []byte {
	lines := strings.Split(string(profile), "\n")
	block := ""
	for i, l := range lines {
		l = strings.TrimSpace(l)
		switch {
		case block != "":
			if l == "</"+block+">" {
				block = ""
			}
		case strings.HasPrefix(l, "<") && strings.HasSuffix(l, ">"):
			block = strings.Trim(l, "<>")
		default:
			if f := strings.Fields(l); len(f) > 0 && f[0] == "auth-user-pass" {
				lines[i] = "auth-user-pass /etc/openvpn/client/" + name + ".pass"
			}
		}
	}
	return []byte(strings.Join(lines, "\n"))
}
