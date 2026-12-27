package geoip_test

import (
	"bytes"
	"net/netip"
	"os"
	"testing"

	"github.com/shuricksumy/trapdoor/internal/geoip"
	"github.com/shuricksumy/trapdoor/internal/geoip/geoiptest"
)

var places = map[string]geoip.Place{
	"203.0.113.0/24":  {Lat: 53.35, Lon: -6.26, City: "Dublin", Country: "Ireland", Code: "IE"},
	"198.51.100.0/25": {Lat: -33.87, Lon: 151.21, City: "A city with a name longer than twenty-nine letters", Country: "Australia", Code: "AU"},
	"2001:db8::/32":   {Lat: 50.11, Lon: 8.68, City: "Frankfurt", Country: "Germany", Code: "DE"},
}

func TestLookup(t *testing.T) {
	for _, bits := range []int{24, 28, 32} {
		b := geoiptest.Build(bits, places)
		db, err := geoip.New(bytes.NewReader(b), int64(len(b)))
		if err != nil {
			t.Fatal(bits, err)
		}
		if db.Created.Year() != 2026 {
			t.Error(bits, "created", db.Created)
		}
		for ip, net := range map[string]string{"203.0.113.9": "203.0.113.0/24", "::ffff:203.0.113.255": "203.0.113.0/24",
			"198.51.100.127": "198.51.100.0/25", "198.51.100.128": "", "192.0.2.1": "", "2001:db8:1::5": "2001:db8::/32", "2001:db9::1": ""} {
			got, ok, err := db.Lookup(netip.MustParseAddr(ip))
			if err != nil || ok != (net != "") || got != places[net] {
				t.Errorf("%d bits, %s: %+v %v %v", bits, ip, got, ok, err)
			}
		}
		if _, ok, err := db.Lookup(netip.Addr{}); ok || err != nil {
			t.Error("no address", ok, err)
		}
	}
}

func TestNotADatabase(t *testing.T) {
	for _, b := range [][]byte{nil, []byte("hello"), []byte("\xab\xcd\xefMaxMind.com"), bytes.Repeat([]byte{0xff}, 300)} {
		if _, err := geoip.New(bytes.NewReader(b), int64(len(b))); err == nil {
			t.Errorf("%q accepted", b)
		}
	}
	if _, err := geoip.Open(t.TempDir() + "/none"); err == nil {
		t.Error("a missing file opened")
	}
}

// A damaged download must give an error or a wrong answer, never a crash or
// an endless loop.
func FuzzLookup(f *testing.F) {
	for _, bits := range []int{24, 28, 32} {
		f.Add(geoiptest.Build(bits, places))
	}
	f.Fuzz(func(_ *testing.T, b []byte) {
		db, err := geoip.New(bytes.NewReader(b), int64(len(b)))
		if err != nil {
			return
		}
		for _, ip := range []string{"203.0.113.9", "198.51.100.1", "2001:db8::1"} {
			_, _, _ = db.Lookup(netip.MustParseAddr(ip))
		}
	})
}

// TestRealDatabase runs against a downloaded DB-IP City Lite.
func TestRealDatabase(t *testing.T) {
	path := os.Getenv("TD_GEOIP_FILE")
	if path == "" {
		t.Skip("TD_GEOIP_FILE is not set")
	}
	db, err := geoip.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	for ip, code := range map[string]string{"193.0.6.139": "NL", "2001:67c:2e8:22::c100:68b": "NL", "133.11.0.1": "JP"} {
		p, ok, err := db.Lookup(netip.MustParseAddr(ip))
		if err != nil || !ok || p.Code != code {
			t.Errorf("%s: %+v %v %v", ip, p, ok, err)
		}
		t.Logf("%s %+v, %s", ip, p, db.Created)
	}
}
