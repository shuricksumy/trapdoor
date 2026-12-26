package history

import (
	"context"
	"database/sql"
	"net/netip"
	"sort"
	"strings"
	"time"
)

// clientAddresses is how many of a client's internet addresses are listed.
const clientAddresses = 10

// ClientRecord is all that was ever recorded about one client.
type ClientRecord struct {
	FirstSeen *time.Time `json:"first_seen,omitempty"` // nil: never connected
	LastSeen  *time.Time `json:"last_seen,omitempty"`
	Sessions  int        `json:"sessions"`
	Total     Traffic    `json:"total"`
	// Addresses it connected from, the latest first.
	Addresses []ClientAddress `json:"addresses"`
}

// ClientAddress is an internet address a client connected from.
type ClientAddress struct {
	IP       string    `json:"ip"`
	Sessions int       `json:"sessions"`
	Last     time.Time `json:"last"`
}

// Client sums up a client's recorded history, back to the first record.
func (s *Stats) Client(ctx context.Context, name string) (ClientRecord, error) {
	r := ClientRecord{Addresses: []ClientAddress{}}
	var in, out sql.NullInt64
	if err := s.DB.QueryRowContext(ctx, `SELECT SUM(bytes_in), SUM(bytes_out) FROM traffic_hourly WHERE agent = ? AND name = ?`,
		s.Agent, name).Scan(&in, &out); err != nil {
		return r, err
	}
	r.Total = Traffic{Upload: in.Int64, Download: out.Int64}

	rows, err := s.DB.QueryContext(ctx, `SELECT real_address, COUNT(*), MIN(connected_at), MAX(COALESCE(disconnected_at, last_seen))
		FROM sessions WHERE agent = ? AND name = ? GROUP BY real_address`, s.Agent, name)
	if err != nil {
		return r, err
	}
	defer func() { _ = rows.Close() }()
	byIP := map[string]*ClientAddress{}
	for rows.Next() {
		var addr string
		var n int
		var first, last int64
		if err := rows.Scan(&addr, &n, &first, &last); err != nil {
			return r, err
		}
		f, l := time.Unix(first, 0).UTC(), time.Unix(last, 0).UTC()
		if r.FirstSeen == nil || f.Before(*r.FirstSeen) {
			r.FirstSeen = &f
		}
		if r.LastSeen == nil || l.After(*r.LastSeen) {
			r.LastSeen = &l
		}
		r.Sessions += n
		ip := hostOf(addr)
		if ip == "" {
			continue
		}
		a := byIP[ip]
		if a == nil {
			a = &ClientAddress{IP: ip}
			byIP[ip] = a
		}
		a.Sessions += n
		if l.After(a.Last) {
			a.Last = l
		}
	}
	if err := rows.Err(); err != nil {
		return r, err
	}
	for _, a := range byIP {
		r.Addresses = append(r.Addresses, *a)
	}
	sort.Slice(r.Addresses, func(i, j int) bool {
		a, b := r.Addresses[i], r.Addresses[j]
		if !a.Last.Equal(b.Last) {
			return a.Last.After(b.Last)
		}
		return a.IP < b.IP
	})
	r.Addresses = r.Addresses[:min(len(r.Addresses), clientAddresses)]
	return r, nil
}

// hostOf is a session's address without its port (a new one on every
// connection) and without OpenVPN's protocol in front ("udp4:").
func hostOf(addr string) string {
	if p, rest, ok := strings.Cut(addr, ":"); ok && (strings.HasPrefix(p, "udp") || strings.HasPrefix(p, "tcp")) {
		addr = rest
	}
	if ap, err := netip.ParseAddrPort(addr); err == nil {
		return ap.Addr().Unmap().String()
	}
	return addr
}
