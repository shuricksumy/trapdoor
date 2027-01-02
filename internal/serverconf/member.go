package serverconf

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"strings"
)

// ErrCustom: a line runs or loads something of the admin's own, and the node
// does not take such lines over.
var ErrCustom = errors.New("runs or loads something of your own on this node, and this node does not allow that")

// ForMember makes the server.conf of a group member from the main server's:
// every line stays, except that set replaces the lines of its directives (an
// empty list drops them), "local" lines go, and addresses in the VPN subnet
// from become the same ones in to. port, proto and subnet are set afterwards
// with Apply. Without custom, lines that run or load something are refused:
// leaving them out could let clients in that a script refuses.
func ForMember(raw string, from, to netip.Prefix, set map[string][]string, custom bool) (string, error) {
	var out []string
	done := map[string]bool{}
	for _, t := range strings.Split(strings.TrimRight(raw, "\n"), "\n") {
		name, args, err := directive(t)
		switch {
		case err != nil:
			return "", fmt.Errorf("server.conf: %q: %w", strings.TrimSpace(t), err)
		case strings.HasPrefix(name, "<"):
			return "", fmt.Errorf("server.conf has a %s block: keep it in a file, then the server can be copied", name)
		case name == "pkcs12":
			return "", errors.New("server.conf has a \"pkcs12\" line, which trapdoor cannot copy to another machine")
		case isCustom(name, args):
			if !custom {
				return "", fmt.Errorf("server.conf has a %q line: it %w", name, ErrCustom)
			}
		case name == "local":
			continue
		default:
			if want, ok := set[name]; ok && name != "" {
				if !done[name] || name == "auth-user-pass-verify" { // the last one counts, and it can be the admin's own
					out = append(out, want...)
				}
				done[name] = true
				continue
			}
		}
		if name != "" {
			if t, err = MoveAddrs(t, from, to); err != nil {
				return "", err
			}
		}
		out = append(out, t)
	}
	return strings.Join(out, "\n") + "\n", nil
}

var ipv4 = regexp.MustCompile(`\b\d{1,3}(\.\d{1,3}){3}\b`)

// MoveAddrs replaces the addresses of the subnet from in text with the ones
// at the same place in to: 10.8.0.11 becomes 10.9.0.11.
func MoveAddrs(text string, from, to netip.Prefix) (string, error) {
	var failed error
	out := ipv4.ReplaceAllStringFunc(text, func(s string) string {
		a, err := netip.ParseAddr(s)
		if err != nil || !from.Contains(a) {
			return s
		}
		b, err := MoveAddr(a, from, to)
		if err != nil {
			failed = err
			return s
		}
		return b.String()
	})
	return out, failed
}

// MoveAddr gives the address at the same place in another subnet.
func MoveAddr(a netip.Addr, from, to netip.Prefix) (netip.Addr, error) {
	n := func(x netip.Addr) uint32 { b := x.As4(); return binary.BigEndian.Uint32(b[:]) }
	off := n(a) - n(from.Masked().Addr())
	if size := uint64(1) << (32 - to.Bits()); uint64(off) >= size {
		return netip.Addr{}, fmt.Errorf("%s has no place in %s: that network is too small", a, to)
	}
	var b [4]byte
	binary.BigEndian.PutUint32(b[:], n(to.Masked().Addr())+off)
	return netip.AddrFrom4(b), nil
}

// MaskOf writes a prefix's mask as OpenVPN does (255.255.255.0).
func MaskOf(p netip.Prefix) string { return mask(p.Bits()) }
