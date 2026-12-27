// Package geoip finds where an IP address is, in a MaxMind DB file (DB-IP
// City Lite). It reads only the few hundred bytes a lookup needs, so the
// file (over 100 MB) is never held in memory.
//
// The format: https://maxmind.github.io/MaxMind-DB/
package geoip

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"net/netip"
	"os"
	"time"
)

// Place is where an address is, as far as the database knows.
type Place struct {
	Lat, Lon float64
	City     string
	Country  string // its English name
	Code     string // ISO 3166: IE
}

// DB is an open database; safe for use by several goroutines.
type DB struct {
	r       io.ReaderAt
	close   func() error
	nodes   uint32 // of the search tree
	bits    uint32 // of one of a node's two records
	v6      bool   // the tree is for IPv6 addresses (IPv4 ones are at ::/96)
	data    int64  // where the data section starts
	end     int64  // where it ends
	Created time.Time
}

const (
	metaMark    = "\xab\xcd\xefMaxMind.com"
	metaMax     = 128 << 10 // the metadata is in the last 128 KiB
	maxDepth    = 16        // of maps, arrays and pointers in each other
	maxValues   = 4096      // per lookup, against a broken file that loops
	maxString   = 64 << 10
	separator   = 16 // zero bytes between the tree and the data
	typePointer = 1
	typeString  = 2
	typeDouble  = 3
	typeBytes   = 4
	typeUint16  = 5
	typeUint32  = 6
	typeMap     = 7
	typeInt32   = 8
	typeUint64  = 9
	typeUint128 = 10
	typeArray   = 11
	typeBool    = 14
	typeFloat   = 15
)

var errBroken = errors.New("the location database is damaged")

// Open opens a database file.
func Open(path string) (*DB, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	db, err := New(f, st.Size())
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	db.close = f.Close
	return db, nil
}

// New reads a database of this size from r.
func New(r io.ReaderAt, size int64) (*DB, error) {
	tail := make([]byte, min(size, metaMax))
	if _, err := r.ReadAt(tail, size-int64(len(tail))); err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	at := bytes.LastIndex(tail, []byte(metaMark))
	if at < 0 {
		return nil, errors.New("not a location database (MaxMind DB)")
	}
	start := size - int64(len(tail)) + int64(at)
	meta := decoder{r: r, base: start + int64(len(metaMark)), end: size}
	v, _, err := meta.value(0, 0)
	if err != nil {
		return nil, err
	}
	m, _ := v.(map[string]any)
	num := func(k string) uint64 { n, _ := m[k].(uint64); return n }
	db := &DB{r: r, nodes: uint32(num("node_count")), bits: uint32(num("record_size")), v6: num("ip_version") == 6, end: start,
		Created: time.Unix(int64(num("build_epoch")), 0).UTC()}
	if num("binary_format_major_version") != 2 || (db.bits != 24 && db.bits != 28 && db.bits != 32) || num("node_count") > math.MaxUint32 || db.nodes == 0 {
		return nil, errors.New("this kind of location database is not supported")
	}
	db.data = int64(db.nodes)*int64(db.bits)/4 + separator
	if db.data > start {
		return nil, errBroken
	}
	return db, nil
}

// Close closes the file.
func (db *DB) Close() error {
	if db.close == nil {
		return nil
	}
	return db.close()
}

// Lookup says where an address is; ok is false when the database does not
// know, or knows only the country's name without a position.
func (db *DB) Lookup(ip netip.Addr) (p Place, ok bool, err error) {
	ip = ip.Unmap()
	if !ip.IsValid() || (ip.Is6() && !db.v6) {
		return Place{}, false, nil
	}
	node := uint32(0)
	if ip.Is4() && db.v6 {
		for range 96 {
			if node >= db.nodes {
				break
			}
			if node, err = db.child(node, 0); err != nil {
				return Place{}, false, err
			}
		}
	}
	for _, b := range ip.AsSlice() {
		for bit := 7; bit >= 0 && node < db.nodes; bit-- {
			if node, err = db.child(node, b>>bit&1); err != nil {
				return Place{}, false, err
			}
		}
	}
	if node == db.nodes {
		return Place{}, false, nil // nothing about this address
	}
	if node < db.nodes+separator {
		return Place{}, false, errBroken
	}
	d := decoder{r: db.r, base: db.data, end: db.end}
	v, _, err := d.value(int64(node-db.nodes-separator), 0)
	if err != nil {
		return Place{}, false, err
	}
	p, ok = place(v)
	return p, ok, nil
}

// child is the left (0) or right (1) record of a node.
func (db *DB) child(node uint32, side byte) (uint32, error) {
	var b [8]byte
	n := db.bits / 4 // bytes per node
	if _, err := db.r.ReadAt(b[:n], int64(node)*int64(n)); err != nil {
		return 0, err
	}
	switch {
	case db.bits == 24 && side == 0:
		return uint32(b[0])<<16 | uint32(b[1])<<8 | uint32(b[2]), nil
	case db.bits == 24:
		return uint32(b[3])<<16 | uint32(b[4])<<8 | uint32(b[5]), nil
	case db.bits == 28 && side == 0:
		return uint32(b[3]>>4)<<24 | uint32(b[0])<<16 | uint32(b[1])<<8 | uint32(b[2]), nil
	case db.bits == 28:
		return uint32(b[3]&15)<<24 | uint32(b[4])<<16 | uint32(b[5])<<8 | uint32(b[6]), nil
	case side == 0:
		return binary.BigEndian.Uint32(b[:4]), nil
	}
	return binary.BigEndian.Uint32(b[4:]), nil
}

func place(v any) (Place, bool) {
	name := func(v any) string {
		m, _ := v.(map[string]any)
		names, _ := m["names"].(map[string]any)
		s, _ := names["en"].(string)
		return s
	}
	m, _ := v.(map[string]any)
	loc, _ := m["location"].(map[string]any)
	lat, ok1 := loc["latitude"].(float64)
	lon, ok2 := loc["longitude"].(float64)
	if !ok1 || !ok2 || !Valid(lat, lon) {
		return Place{}, false
	}
	country, _ := m["country"].(map[string]any)
	code, _ := country["iso_code"].(string)
	return Place{Lat: lat, Lon: lon, City: name(m["city"]), Country: name(country), Code: code}, true
}

// Valid reports whether these are coordinates on Earth.
func Valid(lat, lon float64) bool {
	return lat >= -90 && lat <= 90 && lon >= -180 && lon <= 180 // false for NaN
}

// decoder reads values of a section that starts at base; pointers count
// from there.
type decoder struct {
	r         io.ReaderAt
	base, end int64
	values    int
}

func (d *decoder) read(at int64, n int) ([]byte, error) {
	if at < 0 || n < 0 || d.base+at+int64(n) > d.end {
		return nil, errBroken
	}
	b := make([]byte, n)
	if _, err := d.r.ReadAt(b, d.base+at); err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	return b, nil
}

// value decodes the value at an offset and says where the next one starts.
// Whole numbers are uint64 (int32: int64), maps map[string]any.
func (d *decoder) value(at int64, depth int) (any, int64, error) {
	if d.values++; depth > maxDepth || d.values > maxValues {
		return nil, 0, errBroken
	}
	b, err := d.read(at, 1)
	if err != nil {
		return nil, 0, err
	}
	ctrl := b[0]
	at++
	kind := int(ctrl >> 5)
	if kind == typePointer {
		n := int(ctrl>>3&3) + 1
		if b, err = d.read(at, n); err != nil {
			return nil, 0, err
		}
		to := int64(0)
		if n < 4 {
			to = int64(ctrl & 7)
		}
		for _, x := range b {
			to = to<<8 | int64(x)
		}
		to += [...]int64{0, 2048, 526336, 0}[n-1]
		v, _, err := d.value(to, depth+1)
		return v, at + int64(n), err
	}
	if kind == 0 {
		if b, err = d.read(at, 1); err != nil {
			return nil, 0, err
		}
		kind = int(b[0]) + 7
		at++
	}
	size := int(ctrl & 31)
	if size >= 29 {
		n := size - 28
		if b, err = d.read(at, n); err != nil {
			return nil, 0, err
		}
		size = 0
		for _, x := range b {
			size = size<<8 | int(x)
		}
		size += [...]int{29, 285, 65821}[n-1]
		at += int64(n)
	}
	switch kind {
	case typeMap:
		m := map[string]any{}
		for range size {
			k, next, err := d.value(at, depth+1)
			if err != nil {
				return nil, 0, err
			}
			key, ok := k.(string)
			if !ok {
				return nil, 0, errBroken
			}
			if m[key], at, err = d.value(next, depth+1); err != nil {
				return nil, 0, err
			}
		}
		return m, at, nil
	case typeArray:
		var list []any
		for range size {
			var v any
			if v, at, err = d.value(at, depth+1); err != nil {
				return nil, 0, err
			}
			list = append(list, v)
		}
		return list, at, nil
	case typeBool:
		return size != 0, at, nil
	}
	if size > maxString {
		return nil, 0, errBroken
	}
	if b, err = d.read(at, size); err != nil {
		return nil, 0, err
	}
	at += int64(size)
	switch kind {
	case typeString:
		return string(b), at, nil
	case typeBytes, typeUint128:
		return b, at, nil
	case typeDouble:
		if size != 8 {
			return nil, 0, errBroken
		}
		return math.Float64frombits(binary.BigEndian.Uint64(b)), at, nil
	case typeFloat:
		if size != 4 {
			return nil, 0, errBroken
		}
		return float64(math.Float32frombits(binary.BigEndian.Uint32(b))), at, nil
	case typeUint16, typeUint32, typeUint64, typeInt32:
		if size > 8 {
			return nil, 0, errBroken
		}
		var n uint64
		for _, x := range b {
			n = n<<8 | uint64(x)
		}
		if kind == typeInt32 {
			return int64(int32(uint32(n))), at, nil
		}
		return n, at, nil
	}
	return nil, 0, fmt.Errorf("%w: type %d", errBroken, kind)
}
