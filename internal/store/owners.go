package store

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"
	"time"
)

// Owner is a person or a place that clients of any server belong to.
type Owner struct {
	ID        int64     `json:"id"`
	Kind      string    `json:"kind"` // person | place
	Name      string    `json:"name"`
	Email     string    `json:"email"`
	Note      string    `json:"note"`
	CreatedAt time.Time `json:"created_at"`
}

// ClientKey names a client of a server.
type ClientKey struct {
	Server string `json:"server"`
	Name   string `json:"name"`
}

// Kinds of owners.
const (
	OwnerPerson = "person"
	OwnerPlace  = "place"
)

// ErrOwnerName: another owner has the name.
var ErrOwnerName = errors.New("there is already a person or place with this name")

func ownerErr(err error) error {
	if err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed: owners.name") {
		return ErrOwnerName
	}
	return err
}

// Owners lists every person and place by name.
func (db *DB) Owners(ctx context.Context) ([]Owner, error) {
	rows, err := db.QueryContext(ctx, `SELECT id, kind, name, email, note, created_at FROM owners ORDER BY name COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Owner
	for rows.Next() {
		o, err := scanOwner(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

func scanOwner(row interface{ Scan(...any) error }) (Owner, error) {
	var o Owner
	var at int64
	err := row.Scan(&o.ID, &o.Kind, &o.Name, &o.Email, &o.Note, &at)
	o.CreatedAt = time.Unix(at, 0).UTC()
	return o, err
}

// Owner returns one person or place; ok is false when there is none.
func (db *DB) Owner(ctx context.Context, id int64) (o Owner, ok bool, err error) {
	o, err = scanOwner(db.QueryRowContext(ctx, `SELECT id, kind, name, email, note, created_at FROM owners WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Owner{}, false, nil
	}
	return o, err == nil, err
}

// AddOwner stores a new person or place and returns its id.
func (db *DB) AddOwner(ctx context.Context, o Owner) (int64, error) {
	res, err := db.ExecContext(ctx, `INSERT INTO owners (kind, name, email, note, created_at) VALUES (?, ?, ?, ?, ?)`,
		o.Kind, o.Name, o.Email, o.Note, o.CreatedAt.Unix())
	if err != nil {
		return 0, ownerErr(err)
	}
	return res.LastInsertId()
}

// UpdateOwner stores everything but the creation time.
func (db *DB) UpdateOwner(ctx context.Context, o Owner) error {
	_, err := db.ExecContext(ctx, `UPDATE owners SET kind = ?, name = ?, email = ?, note = ? WHERE id = ?`,
		o.Kind, o.Name, o.Email, o.Note, o.ID)
	return ownerErr(err)
}

// RemoveOwner deletes a person or place; its devices and clients then belong
// to nobody.
func (db *DB) RemoveOwner(ctx context.Context, id int64) error {
	if _, err := db.ExecContext(ctx, `DELETE FROM owners WHERE id = ?`, id); err != nil { // see the foreign keys
		return err
	}
	return db.SetLocation(ctx, Location{Kind: LocationOwner, Item: strconv.FormatInt(id, 10)})
}

// Device is a phone, laptop or router: it holds connections (clients of any
// server) and belongs to a person, a place or nobody.
type Device struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	Comment   string    `json:"comment"`
	OwnerID   int64     `json:"owner_id"` // 0: nobody
	CreatedAt time.Time `json:"created_at"`
}

const deviceColumns = `id, name, comment, COALESCE(owner_id, 0), created_at`

func scanDevice(row interface{ Scan(...any) error }) (Device, error) {
	var d Device
	var at int64
	err := row.Scan(&d.ID, &d.Name, &d.Comment, &d.OwnerID, &at)
	d.CreatedAt = time.Unix(at, 0).UTC()
	return d, err
}

// Devices lists every device by name.
func (db *DB) Devices(ctx context.Context) ([]Device, error) {
	rows, err := db.QueryContext(ctx, `SELECT `+deviceColumns+` FROM devices ORDER BY name COLLATE NOCASE, id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Device
	for rows.Next() {
		d, err := scanDevice(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// Device returns one device; ok is false when there is none.
func (db *DB) Device(ctx context.Context, id int64) (d Device, ok bool, err error) {
	d, err = scanDevice(db.QueryRowContext(ctx, `SELECT `+deviceColumns+` FROM devices WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Device{}, false, nil
	}
	return d, err == nil, err
}

// AddDevice stores a new device and returns its id.
func (db *DB) AddDevice(ctx context.Context, d Device) (int64, error) {
	res, err := db.ExecContext(ctx, `INSERT INTO devices (name, comment, owner_id, created_at) VALUES (?, ?, NULLIF(?, 0), ?)`,
		d.Name, d.Comment, d.OwnerID, d.CreatedAt.Unix())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// UpdateDevice stores everything but the creation time.
func (db *DB) UpdateDevice(ctx context.Context, d Device) error {
	_, err := db.ExecContext(ctx, `UPDATE devices SET name = ?, comment = ?, owner_id = NULLIF(?, 0) WHERE id = ?`, d.Name, d.Comment, d.OwnerID, d.ID)
	return err
}

// RemoveDevice deletes a device; its clients stay with its owner, if it had one.
func (db *DB) RemoveDevice(ctx context.Context, id int64) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `INSERT INTO owner_clients (agent, client, owner_id)
		SELECT c.agent, c.client, d.owner_id FROM device_clients c JOIN devices d ON d.id = c.device_id
		WHERE d.id = ? AND d.owner_id IS NOT NULL
		ON CONFLICT (agent, client) DO UPDATE SET owner_id = excluded.owner_id`, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM devices WHERE id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM locations WHERE kind = ? AND item = ?`, LocationDevice, id); err != nil {
		return err
	}
	return tx.Commit()
}

// Placement is where a client belongs: on a device and / or to an owner
// (the device's, when it is on one); 0 = none.
type Placement struct{ Owner, Device int64 }

// Placements is where each client belongs; clients that belong nowhere are
// left out.
func (db *DB) Placements(ctx context.Context) (map[ClientKey]Placement, error) {
	rows, err := db.QueryContext(ctx, `SELECT agent, client, owner_id, 0 FROM owner_clients
		UNION ALL SELECT c.agent, c.client, COALESCE(d.owner_id, 0), d.id FROM device_clients c JOIN devices d ON d.id = c.device_id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[ClientKey]Placement{}
	for rows.Next() {
		var k ClientKey
		var p Placement
		if err := rows.Scan(&k.Server, &k.Name, &p.Owner, &p.Device); err != nil {
			return nil, err
		}
		if out[k].Device == 0 {
			out[k] = p
		}
	}
	return out, rows.Err()
}

// AssignClients gives add to the owner directly (also from another one, or
// from a device) and takes remove away from it; all or nothing. alwaysOn
// marks the added ones.
func (db *DB) AssignClients(ctx context.Context, owner int64, add, remove []ClientKey, alwaysOn bool) error {
	return db.place(ctx, `DELETE FROM owner_clients WHERE agent = ? AND client = ? AND owner_id = ?`,
		`INSERT INTO owner_clients (agent, client, owner_id) VALUES (?, ?, ?)`, owner, add, remove, alwaysOn)
}

// AssignToDevice is AssignClients for a device.
func (db *DB) AssignToDevice(ctx context.Context, device int64, add, remove []ClientKey, alwaysOn bool) error {
	return db.place(ctx, `DELETE FROM device_clients WHERE agent = ? AND client = ? AND device_id = ?`,
		`INSERT INTO device_clients (agent, client, device_id) VALUES (?, ?, ?)`, device, add, remove, alwaysOn)
}

func (db *DB) place(ctx context.Context, del, ins string, id int64, add, remove []ClientKey, alwaysOn bool) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, k := range remove {
		if _, err := tx.ExecContext(ctx, del, k.Server, k.Name, id); err != nil {
			return err
		}
	}
	for _, k := range add {
		// A client is in one place only.
		if err := forgetPlace(ctx, tx, k); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, ins, k.Server, k.Name, id); err != nil {
			return err
		}
		if !alwaysOn {
			continue
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO client_info (agent, client, always_on) VALUES (?, ?, 1)
			ON CONFLICT (agent, client) DO UPDATE SET always_on = 1`, k.Server, k.Name); err != nil {
			return err
		}
	}
	return tx.Commit()
}

type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func forgetPlace(ctx context.Context, e execer, k ClientKey) error {
	for _, t := range []string{"owner_clients", "device_clients"} {
		if _, err := e.ExecContext(ctx, `DELETE FROM `+t+` WHERE agent = ? AND client = ?`, k.Server, k.Name); err != nil {
			return err
		}
	}
	return nil
}

// ForgetClientOwner drops where a deleted client belonged.
func (db *DB) ForgetClientOwner(ctx context.Context, agent, client string) error {
	return forgetPlace(ctx, db, ClientKey{Server: agent, Name: client})
}

// NodeInfos is what each node is for, in the admin's words (node → text;
// "" is the web UI's own node).
func (db *DB) NodeInfos(ctx context.Context) (map[string]string, error) {
	return db.texts(ctx, `SELECT node, description FROM node_info`)
}

// SetNodeInfo says what a node is for; empty removes it.
func (db *DB) SetNodeInfo(ctx context.Context, node, text string) error {
	if text == "" {
		_, err := db.ExecContext(ctx, `DELETE FROM node_info WHERE node = ?`, node)
		return err
	}
	_, err := db.ExecContext(ctx, `INSERT INTO node_info (node, description) VALUES (?, ?)
		ON CONFLICT (node) DO UPDATE SET description = excluded.description`, node, text)
	return err
}

// Purposes is what each server is for, in the admin's words (server → text).
func (db *DB) Purposes(ctx context.Context) (map[string]string, error) {
	return db.texts(ctx, `SELECT agent, purpose FROM server_purpose`)
}

// texts reads a query of two text columns into a map.
func (db *DB) texts(ctx context.Context, query string) (map[string]string, error) {
	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, rows.Err()
}

// SetPurpose says what a server is for; empty removes it.
func (db *DB) SetPurpose(ctx context.Context, agent, purpose string) error {
	if purpose == "" {
		_, err := db.ExecContext(ctx, `DELETE FROM server_purpose WHERE agent = ?`, agent)
		return err
	}
	_, err := db.ExecContext(ctx, `INSERT INTO server_purpose (agent, purpose) VALUES (?, ?)
		ON CONFLICT (agent) DO UPDATE SET purpose = excluded.purpose`, agent, purpose)
	return err
}

// ForgetServer drops a removed server's purpose and its clients' owners.
func (db *DB) ForgetServer(ctx context.Context, agent string) error {
	for _, t := range []string{"owner_clients", "device_clients"} {
		if _, err := db.ExecContext(ctx, `DELETE FROM `+t+` WHERE agent = ?`, agent); err != nil {
			return err
		}
	}
	return db.SetPurpose(ctx, agent, "")
}

// LastSeen is when each client of any server was last connected.
func (db *DB) LastSeen(ctx context.Context) (map[ClientKey]time.Time, error) {
	rows, err := db.QueryContext(ctx, `SELECT agent, name, MAX(last_seen) FROM sessions GROUP BY agent, name`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[ClientKey]time.Time{}
	for rows.Next() {
		var k ClientKey
		var at int64
		if err := rows.Scan(&k.Server, &k.Name, &at); err != nil {
			return nil, err
		}
		out[k] = time.Unix(at, 0).UTC()
	}
	return out, rows.Err()
}
