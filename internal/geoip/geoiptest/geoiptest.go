// Package geoiptest writes small location databases for tests.
package geoiptest

import (
	"encoding/binary"
	"math"
	"net/netip"
	"sort"

	"github.com/shuricksumy/trapdoor/internal/geoip"
)

// Build is a MaxMind DB for IPv6 (IPv4 at ::/96) with records of 24, 28 or
// 32 bits that knows these networks. They must not overlap.
func Build(bits int, places map[string]geoip.Place) []byte {
	type node [2]int // > 0: node, < 0: data offset -(n+1), 0: nothing
	tree := []node{{}}
	var data []byte
	var nets []string
	for n := range places {
		nets = append(nets, n)
	}
	sort.Strings(nets)
	for i, n := range nets {
		if i == 0 {
			data = append(data, str("Europe")...) // the first value: pointed to below
		}
		p := netip.MustParsePrefix(n)
		addr, length := p.Addr().As16(), p.Bits()
		if p.Addr().Is4() {
			addr = [16]byte{}
			v4 := p.Addr().As4()
			copy(addr[12:], v4[:])
			length += 96
		}
		at := 0
		for b := range length {
			side := int(addr[b/8] >> (7 - b%8) & 1)
			if b == length-1 {
				tree[at][side] = -(len(data) + 1)
				break
			}
			if tree[at][side] == 0 {
				tree = append(tree, node{})
				tree[at][side] = len(tree) - 1
			}
			at = tree[at][side]
		}
		pl := places[n]
		data = append(data, obj(
			"continent", []byte{1 << 5, 0}, // a pointer to offset 0
			"city", obj("names", obj("en", str(pl.City))),
			"country", obj("iso_code", str(pl.Code), "names", obj("en", str(pl.Country))),
			"location", obj("latitude", double(pl.Lat), "longitude", double(pl.Lon)))...)
	}
	var out []byte
	rec := func(v int) uint32 {
		switch {
		case v > 0:
			return uint32(v)
		case v < 0:
			return uint32(len(tree) + 16 - v - 1)
		}
		return uint32(len(tree))
	}
	for _, n := range tree {
		l, r := rec(n[0]), rec(n[1])
		switch bits {
		case 24:
			out = append(out, byte(l>>16), byte(l>>8), byte(l), byte(r>>16), byte(r>>8), byte(r))
		case 28:
			out = append(out, byte(l>>16), byte(l>>8), byte(l), byte(l>>24<<4|r>>24), byte(r>>16), byte(r>>8), byte(r))
		default:
			out = binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint32(out, l), r)
		}
	}
	out = append(out, make([]byte, 16)...)
	out = append(out, data...)
	out = append(out, "\xab\xcd\xefMaxMind.com"...)
	return append(out, obj("node_count", num(6, uint64(len(tree))), "record_size", num(5, uint64(bits)), "ip_version", num(5, 6),
		"binary_format_major_version", num(5, 2), "build_epoch", num(9, 1796083200))...)
}

func head(kind, size int) []byte {
	var ext []byte
	if kind > 7 {
		ext, kind = []byte{byte(kind - 7)}, 0
	}
	if size < 29 {
		return append([]byte{byte(kind<<5 | size)}, ext...)
	}
	return append(append([]byte{byte(kind<<5 | 29)}, ext...), byte(size-29))
}

func str(s string) []byte { return append(head(2, len(s)), s...) }

func double(f float64) []byte {
	return binary.BigEndian.AppendUint64(head(3, 8), math.Float64bits(f))
}

func num(kind int, n uint64) []byte {
	b := binary.BigEndian.AppendUint64(nil, n)
	for len(b) > 0 && b[0] == 0 {
		b = b[1:]
	}
	return append(head(kind, len(b)), b...)
}

func obj(kv ...any) []byte {
	out := head(7, len(kv)/2)
	for i := 0; i < len(kv); i += 2 {
		out = append(append(out, str(kv[i].(string))...), kv[i+1].([]byte)...)
	}
	return out
}
