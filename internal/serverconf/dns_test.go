package serverconf

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestSplitDNS(t *testing.T) {
	s := Parse(sample)
	if Apply(sample, s) != Apply(sample, Parse(Apply(sample, s))) || strings.Contains(Apply(sample, s), `push "dns`) {
		t.Fatal("dns lines without split DNS")
	}
	s.Domain, s.SplitDNS = "corp.example.com", []string{"example.com", "example.net"}
	if err := Validate(s); err != nil {
		t.Fatal(err)
	}
	on := Apply(sample, s)
	for _, want := range []string{
		`push "dhcp-option DNS 1.1.1.1"`, `push "dhcp-option DNS 1.0.0.1"`, `push "dhcp-option DOMAIN corp.example.com"`, // for older clients
		`push "dns server 0 address 1.1.1.1 1.0.0.1"`,
		`push "dns server 0 resolve-domains example.com example.net"`,
		`push "dns search-domains corp.example.com"`,
	} {
		if strings.Count(on, want+"\n") != 1 {
			t.Errorf("want once %q in:\n%s", want, on)
		}
	}
	got := Parse(on)
	if !slices.Equal(got.SplitDNS, s.SplitDNS) || len(got.DNSLines) != 0 {
		t.Errorf("parsed back: %+v", got)
	}
	if again := Apply(on, got); again != on {
		t.Errorf("saving without a change changed the file:\n%s", again)
	}

	// Another DNS server and no search domain: the dns lines follow.
	got.DNS, got.Domain = []string{"10.8.0.1"}, ""
	next := Apply(on, got)
	if !strings.Contains(next, `push "dns server 0 address 10.8.0.1"`) || strings.Contains(next, "1.1.1.1") || strings.Contains(next, "search-domains") {
		t.Errorf("DNS changed:\n%s", next)
	}
	// Off again: only the dns lines go.
	off := Parse(on)
	off.SplitDNS = nil
	if out := Apply(on, off); strings.Contains(out, `push "dns `) || !strings.Contains(out, `push "dhcp-option DNS 1.1.1.1"`) {
		t.Errorf("off:\n%s", out)
	}
}

// Lines written by hand: taken over only when they say what the form shows,
// in any order; otherwise shown and kept, whatever else is saved.
func TestSplitDNSByHand(t *testing.T) {
	base := "port 1194\nproto udp\nserver 10.8.0.0 255.255.255.0\ntopology subnet\n" +
		"push \"dhcp-option DNS 10.8.0.1\"\npush \"dhcp-option DOMAIN corp.example.com\"\n"
	same := "push \"dns search-domains corp.example.com\"\npush \"dns server 0 resolve-domains example.com\"\npush \"dns server 0 address 10.8.0.1\"\n"
	if s := Parse(base + same); !slices.Equal(s.SplitDNS, []string{"example.com"}) || len(s.DNSLines) != 0 {
		t.Errorf("not taken over: %+v", s)
	} else if out := Apply(base+same, s); out != base+same {
		t.Errorf("changed:\n%s", out)
	}
	for name, lines := range map[string]string{
		"other address":  "push \"dns server 0 address 10.8.0.2\"\npush \"dns server 0 resolve-domains example.com\"\npush \"dns search-domains corp.example.com\"\n",
		"with a port":    "push \"dns server 0 address 10.8.0.1:5353\"\npush \"dns server 0 resolve-domains example.com\"\npush \"dns search-domains corp.example.com\"\n",
		"no search":      "push \"dns server 0 address 10.8.0.1\"\npush \"dns server 0 resolve-domains example.com\"\n",
		"another server": same + "push \"dns server 1 address 10.8.0.9\"\n",
		"dnssec":         same + "push \"dns server 0 dnssec yes\"\n",
		"no split":       "push \"dns server 0 address 10.8.0.1\"\npush \"dns search-domains corp.example.com\"\n",
		"comment":        "push \"dns server 0 address 10.8.0.1\" # adguard\npush \"dns server 0 resolve-domains example.com\"\npush \"dns search-domains corp.example.com\"\n",
		"single quotes":  "push 'dns server 0 address 10.8.0.1'\npush 'dns server 0 resolve-domains example.com'\n",
	} {
		s := Parse(base + lines)
		if len(s.SplitDNS) != 0 || len(s.DNSLines) != strings.Count(lines, "\n") {
			t.Errorf("%s: %+v", name, s)
		}
		s.MaxClients, s.DNS, s.SplitDNS = 5, []string{"10.8.0.7"}, []string{"other.example"}
		out := Apply(base+lines, s)
		if !strings.Contains(out, lines) || strings.Contains(out, "other.example") || !strings.Contains(out, "max-clients 5") {
			t.Errorf("%s: not kept:\n%s", name, out)
		}
	}
}

// OpenVPN reads 16 words and 255 characters per line.
func TestSplitDNSLong(t *testing.T) {
	s := Parse(sample)
	s.DNS = nil
	for i := range maxDNSServers {
		s.DNS = append(s.DNS, fmt.Sprintf("2001:db8:1111:2222:3333:4444:5555:%x", 0x6660+i))
	}
	for i := range 35 {
		s.SplitDNS = append(s.SplitDNS, fmt.Sprintf("a-rather-long-department-name-%d.example.com", i))
	}
	s.SplitDNS = append(s.SplitDNS, strings.Repeat("abcdefghi.", 17)+"example")
	if err := Validate(s); err != nil {
		t.Fatal(err)
	}
	out := Apply(sample, s)
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(l, `push "dns`) && (len(l) > 255 || len(strings.Fields(strings.TrimPrefix(l, "push "))) > 15) {
			t.Errorf("too long for OpenVPN (%d): %s", len(l), l)
		}
	}
	if got := Parse(out); !slices.Equal(got.SplitDNS, s.SplitDNS) || Apply(out, got) != out {
		t.Errorf("round trip: %+v", got)
	}
}

func TestSplitDNSInvalid(t *testing.T) {
	for name, mut := range map[string]func(*Settings){
		"no DNS server": func(s *Settings) { s.DNS = nil },
		"nine servers":  func(s *Settings) { s.DNS = slices.Repeat([]string{"10.8.0.1"}, 9) },
		"wildcard":      func(s *Settings) { s.SplitDNS = []string{"*.example.com"} },
		"leading dot":   func(s *Settings) { s.SplitDNS = []string{".example.com"} },
		"quote":         func(s *Settings) { s.SplitDNS = []string{"example.com\"\nscript-security 3"} },
		"space":         func(s *Settings) { s.SplitDNS = []string{"example.com example.net"} },
		"address":       func(s *Settings) { s.SplitDNS = []string{"10.8.0.1"} },
		"twice":         func(s *Settings) { s.SplitDNS = []string{"example.com", "Example.com"} },
		"too long":      func(s *Settings) { s.SplitDNS = []string{strings.Repeat("abcdefghi.", 19) + "example"} },
	} {
		s := Parse(sample)
		s.SplitDNS = []string{"example.com"}
		mut(&s)
		if err := Validate(s); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}
