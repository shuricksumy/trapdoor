package serverconf

import (
	"encoding/binary"
	"fmt"
	"net/netip"
	"regexp"
	"strings"
)

// noMember are directives that run or load something from the main server's
// machine. Leaving them out could let clients in that the script refuses, so
// such a server cannot be copied.
var noMember = map[string]bool{
	"up": true, "down": true, "route-up": true, "route-pre-down": true, "ipchange": true, "plugin": true,
	"client-connect": true, "client-disconnect": true, "learn-address": true, "tls-verify": true,
	"client-crresponse": true, "tls-crypt-v2-verify": true, "pkcs12": true,
}

// ForMember makes the server.conf of a group member from the main server's:
// every line stays, except that set replaces the lines of its directives (an
// empty list drops them), "local" lines go, and addresses in the VPN subnet
// from become the same ones in to. port, proto and subnet are set afterwards
// with Apply.
func ForMember(raw string, from, to netip.Prefix, set map[string][]string) (string, error) {
	var out []string
	done := map[string]bool{}
	for _, l := range parseLines(raw) {
		switch {
		case strings.HasPrefix(l.name, "<"):
			return "", fmt.Errorf("server.conf has a %s block: keep it in a file, then the server can be copied", l.name)
		case noMember[l.name], l.name == "auth-user-pass-verify" && set[l.name] == nil:
			return "", fmt.Errorf("server.conf has a %q line, which trapdoor cannot copy to another machine", l.name)
		case l.name == "local":
			continue
		}
		if want, ok := set[l.name]; ok && l.name != "" {
			if !done[l.name] {
				out = append(out, want...)
			}
			done[l.name] = true
			continue
		}
		if l.name != "" {
			t, err := MoveAddrs(l.text, from, to)
			if err != nil {
				return "", err
			}
			l.text = t
		}
		out = append(out, l.text)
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
