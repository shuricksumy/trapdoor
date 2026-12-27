package store

import (
	"context"
	"database/sql"
	"errors"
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

// RemoveOwner deletes a person or place; its clients then belong to nobody.
func (db *DB) RemoveOwner(ctx context.Context, id int64) error {
	_, err := db.ExecContext(ctx, `DELETE FROM owners WHERE id = ?`, id) // owner_clients: ON DELETE CASCADE
	return err
}

// ClientOwners is whom each client belongs to (client → owner id); clients
// that belong to nobody are left out.
func (db *DB) ClientOwners(ctx context.Context) (map[ClientKey]int64, error) {
	rows, err := db.QueryContext(ctx, `SELECT agent, client, owner_id FROM owner_clients`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[ClientKey]int64{}
	for rows.Next() {
		var k ClientKey
		var id int64
		if err := rows.Scan(&k.Server, &k.Name, &id); err != nil {
			return nil, err
		}
		out[k] = id
	}
	return out, rows.Err()
}

// AssignClients gives add to the owner (also from another one) and takes
// remove away from it; all or nothing. alwaysOn marks the added ones.
func (db *DB) AssignClients(ctx context.Context, id int64, add, remove []ClientKey, alwaysOn bool) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, k := range remove {
		if _, err := tx.ExecContext(ctx, `DELETE FROM owner_clients WHERE agent = ? AND client = ? AND owner_id = ?`, k.Server, k.Name, id); err != nil {
			return err
		}
	}
	for _, k := range add {
		if _, err := tx.ExecContext(ctx, `INSERT INTO owner_clients (agent, client, owner_id) VALUES (?, ?, ?)
			ON CONFLICT (agent, client) DO UPDATE SET owner_id = excluded.owner_id`, k.Server, k.Name, id); err != nil {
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

// ForgetClientOwner drops a deleted client's owner.
func (db *DB) ForgetClientOwner(ctx context.Context, agent, client string) error {
	_, err := db.ExecContext(ctx, `DELETE FROM owner_clients WHERE agent = ? AND client = ?`, agent, client)
	return err
}

// Purposes is what each server is for, in the admin's words (server → text).
func (db *DB) Purposes(ctx context.Context) (map[string]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT agent, purpose FROM server_purpose`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]string{}
	for rows.Next() {
		var a, p string
		if err := rows.Scan(&a, &p); err != nil {
			return nil, err
		}
		out[a] = p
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
	if _, err := db.ExecContext(ctx, `DELETE FROM owner_clients WHERE agent = ?`, agent); err != nil {
		return err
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
