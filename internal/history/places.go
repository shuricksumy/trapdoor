package history

import (
	"context"
	"sort"
	"time"

	"github.com/shuricksumy/trapdoor/internal/store"
)

// Stay is the time a client was connected from one internet address.
type Stay struct {
	Client   store.ClientKey
	IP       string
	Sessions int
	Seconds  int64
	First    time.Time
	Last     time.Time
	Online   bool // connected from there now
}

// Stays lists the addresses these clients were connected from since a time
// (zero: ever), the latest first. A session that moved to another network
// counts for each of its addresses.
func Stays(ctx context.Context, db *store.DB, clients []store.ClientKey, since time.Time) ([]Stay, error) {
	from := int64(0)
	if !since.IsZero() {
		from = since.Unix()
	}
	var out []Stay
	for _, c := range clients {
		list, err := stays(ctx, db, c, from)
		if err != nil {
			return nil, err
		}
		out = append(out, list...)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Last.After(out[j].Last) })
	return out, nil
}

func stays(ctx context.Context, db *store.DB, c store.ClientKey, from int64) ([]Stay, error) {
	// One row per address of a session: the earlier ones with their end, then
	// the last one (until = the end of the session).
	rows, err := db.QueryContext(ctx, `
		SELECT s.id, m.address, s.connected_at, m.until, 0 FROM sessions s JOIN session_moves m ON m.session_id = s.id
			WHERE s.agent = ?1 AND s.name = ?2 AND COALESCE(s.disconnected_at, s.last_seen) >= ?3
		UNION ALL
		SELECT id, real_address, connected_at, COALESCE(disconnected_at, last_seen), 1 + (disconnected_at IS NULL) FROM sessions
			WHERE agent = ?1 AND name = ?2 AND COALESCE(disconnected_at, last_seen) >= ?3
		ORDER BY 1, 5, 4`, c.Server, c.Name, from)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Stay
	index := map[string]int{}
	var session, at int64 // the session being read, and when its next address began
	counted := map[string]bool{}
	for rows.Next() {
		var id, start, until, last int64
		var addr string
		if err := rows.Scan(&id, &addr, &start, &until, &last); err != nil {
			return nil, err
		}
		if id != session {
			session, at = id, start
			clear(counted)
		}
		begin := max(at, from)
		at = max(at, until)
		ip := hostOf(addr)
		if ip == "" || until < begin {
			continue
		}
		i, ok := index[ip]
		if !ok {
			i = len(out)
			index[ip] = i
			out = append(out, Stay{Client: c, IP: ip, First: time.Unix(begin, 0).UTC()})
		}
		x := &out[i]
		if !counted[ip] {
			counted[ip] = true
			x.Sessions++
		}
		x.Seconds += until - begin
		if t := time.Unix(begin, 0).UTC(); t.Before(x.First) {
			x.First = t
		}
		if t := time.Unix(until, 0).UTC(); t.After(x.Last) {
			x.Last = t
		}
		x.Online = x.Online || last == 2
	}
	return out, rows.Err()
}
