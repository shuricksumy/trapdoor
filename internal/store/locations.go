package store

import "context"

// Where something is on the map (Location.Kind), and how that is known
// (Location.Mode; no row: by IP address).
const (
	LocationNode   = "node"
	LocationOwner  = "owner"
	LocationDevice = "device"

	LocationSet    = "set"
	LocationHidden = "hidden"
)

// Location is where an admin put a node, owner or device on the map.
type Location struct {
	Kind string  `json:"kind"`
	Item string  `json:"item"` // a node's name ("": the web UI's own), an owner's or device's id
	Mode string  `json:"mode"`
	Lat  float64 `json:"lat"`
	Lon  float64 `json:"lon"`
	Name string  `json:"name"` // of the place, in the admin's words
}

// Locations are all that were set.
func (db *DB) Locations(ctx context.Context) ([]Location, error) {
	rows, err := db.QueryContext(ctx, `SELECT kind, item, mode, lat, lon, name FROM locations ORDER BY kind, item`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Location{}
	for rows.Next() {
		var l Location
		if err := rows.Scan(&l.Kind, &l.Item, &l.Mode, &l.Lat, &l.Lon, &l.Name); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// SetLocation stores a location; without a mode it is found by IP address again.
func (db *DB) SetLocation(ctx context.Context, l Location) error {
	if l.Mode == "" {
		_, err := db.ExecContext(ctx, `DELETE FROM locations WHERE kind = ? AND item = ?`, l.Kind, l.Item)
		return err
	}
	_, err := db.ExecContext(ctx, `INSERT INTO locations (kind, item, mode, lat, lon, name) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (kind, item) DO UPDATE SET mode = excluded.mode, lat = excluded.lat, lon = excluded.lon, name = excluded.name`,
		l.Kind, l.Item, l.Mode, l.Lat, l.Lon, l.Name)
	return err
}

// LastAddresses is the address (with its port) each client of any server
// last connected from.
func (db *DB) LastAddresses(ctx context.Context) (map[ClientKey]string, error) {
	// SQLite takes the other columns from the row with the MAX.
	rows, err := db.QueryContext(ctx, `SELECT agent, name, MAX(connected_at), real_address FROM sessions WHERE real_address <> '' GROUP BY agent, name`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[ClientKey]string{}
	for rows.Next() {
		var k ClientKey
		var at int64
		var from string
		if err := rows.Scan(&k.Server, &k.Name, &at, &from); err != nil {
			return nil, err
		}
		out[k] = from
	}
	return out, rows.Err()
}
