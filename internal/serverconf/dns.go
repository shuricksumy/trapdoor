package serverconf

import (
	"net/netip"
	"slices"
	"strings"
)

// Split DNS: clients ask the VPN's DNS servers only for the listed domains,
// with OpenVPN 2.6's --dns option:
//
//	push "dns server 0 address 10.8.0.1"
//	push "dns server 0 resolve-domains example.com"
//	push "dns search-domains corp.example.com"
//
// They are pushed next to the "dhcp-option" lines: clients that know --dns
// use it instead of them, older ones log the unknown option and go on.

// maxDNSServers is how many addresses one "dns server" group takes.
const maxDNSServers = 8

// OpenVPN takes up to 16 words and 255 characters per line; longer lists go
// on several lines, which it adds up.
const (
	dnsLineItems = 10
	dnsLineChars = 230
	maxDomainLen = 180
)

// splitDNSLines are the "dns" lines trapdoor writes for s.
func splitDNSLines(s Settings) (address, domains, search []string) {
	if len(s.SplitDNS) == 0 {
		return nil, nil, nil
	}
	if s.Domain != "" {
		search = []string{`push "dns search-domains ` + s.Domain + `"`}
	}
	return pushList("dns server 0 address", s.DNS), pushList("dns server 0 resolve-domains", s.SplitDNS), search
}

// pushList writes `push "<option> <item> <item>…"`, on several lines if long.
func pushList(option string, items []string) []string {
	var out []string
	cur, n := "", 0
	flush := func() {
		if n > 0 {
			out = append(out, `push "`+option+cur+`"`)
		}
		cur, n = "", 0
	}
	for _, it := range items {
		if n == dnsLineItems || len(option)+len(cur)+len(it) > dnsLineChars {
			flush()
		}
		cur += " " + it
		n++
	}
	flush()
	return out
}

// isDNSPush: a pushed --dns option (also in single quotes, which only a
// hand-written file has).
func isDNSPush(l line) bool {
	return l.name == "push" && len(l.args) > 0 && strings.Trim(l.args[0], `"'`) == "dns"
}

// splitDNS reads the pushed "dns" lines: the split DNS domains when they are
// just what trapdoor writes for these DNS servers and this search domain, or
// the lines as they are when they say anything else (custom). The form must
// not change what it cannot show.
func splitDNS(lines []line, dns []string, domain string) (domains, custom []string) {
	var have []string
	for _, l := range lines {
		if !isDNSPush(l) {
			continue
		}
		have = append(have, strings.Join(l.args, " "))
		custom = append(custom, strings.TrimSpace(l.text))
		if l.push("dns", "server", "0", "resolve-domains") {
			domains = append(domains, l.args[4:]...)
		}
	}
	if len(have) == 0 {
		return nil, nil
	}
	var want []string
	a, d, s := splitDNSLines(Settings{DNS: dns, Domain: domain, SplitDNS: domains})
	for _, l := range parseLines(strings.Join(slices.Concat(a, d, s), "\n")) {
		want = append(want, strings.Join(l.args, " "))
	}
	slices.Sort(have)
	slices.Sort(want)
	if slices.Equal(have, want) && len(domains) > 0 && validSplitDNS(dns, domains) == "" {
		return domains, nil
	}
	return nil, custom
}

// validSplitDNS says what is wrong with split DNS domains ("" = fine).
func validSplitDNS(dns, domains []string) string {
	if len(domains) == 0 {
		return ""
	}
	if len(dns) == 0 {
		return "split DNS domains need a DNS server"
	}
	if len(dns) > maxDNSServers {
		return "split DNS works with up to 8 DNS servers"
	}
	for i, d := range domains {
		if len(d) > maxDomainLen || !domainRe.MatchString(d) {
			return "split DNS domain \"" + d + "\" is not valid (e.g. example.com, without * or a leading dot)"
		}
		if _, err := netip.ParseAddr(d); err == nil {
			return "split DNS domain \"" + d + "\" is an address, not a domain"
		}
		if slices.ContainsFunc(domains[:i], func(o string) bool { return strings.EqualFold(o, d) }) {
			return "split DNS domain \"" + d + "\" is listed twice"
		}
	}
	return ""
}
