// Package store is the web process database (SQLite, pure Go, no cgo).
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "github.com/ncruces/go-sqlite3/driver" // database/sql driver "sqlite3"
	_ "github.com/ncruces/go-sqlite3/embed"  // bundled SQLite build
)

// DB wraps the database handle.
type DB struct {
	*sql.DB
	path string
}

// Open opens (creating if needed) the database file at path and applies
// migrations.
func Open(ctx context.Context, path string) (*DB, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	dsn := "file:" + path + "?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=journal_mode(wal)&_txlock=immediate"
	sqlDB, err := sql.Open("sqlite3", dsn)
	if err != nil {
		return nil, err
	}
	db := &DB{DB: sqlDB, path: path}
	// A new file switched to WAL by two processes at once (web starting
	// while "trapdoor user add" runs) answers "database is locked" without
	// waiting for busy_timeout: try again for a few seconds.
	for try := 1; ; try++ {
		err = db.migrate(ctx)
		if err == nil || try == 20 || !strings.Contains(err.Error(), "database is locked") {
			break
		}
		select {
		case <-ctx.Done():
		case <-time.After(time.Duration(try) * 25 * time.Millisecond):
		}
	}
	if err != nil {
		_ = sqlDB.Close()
		return nil, fmt.Errorf("migrate %s: %w", path, err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		_ = sqlDB.Close()
		return nil, err
	}
	return db, nil
}

// migrations are applied in order; never edit one that has been released.
var migrations = []string{
	// 1: session history and hourly traffic
	`CREATE TABLE sessions (
		id              INTEGER PRIMARY KEY,
		agent           TEXT    NOT NULL,
		name            TEXT    NOT NULL,
		client_id       INTEGER NOT NULL,
		real_address    TEXT    NOT NULL,
		virtual_address TEXT    NOT NULL DEFAULT '',
		connected_at    INTEGER NOT NULL, -- unix seconds
		last_seen       INTEGER NOT NULL,
		disconnected_at INTEGER,          -- NULL while connected
		bytes_in        INTEGER NOT NULL DEFAULT 0, -- received by the server (user upload)
		bytes_out       INTEGER NOT NULL DEFAULT 0, -- sent by the server (user download)
		UNIQUE (agent, client_id, connected_at)
	);
	CREATE INDEX sessions_active ON sessions (agent, disconnected_at);
	CREATE INDEX sessions_name_time ON sessions (name, connected_at);

	CREATE TABLE traffic_hourly (
		agent     TEXT    NOT NULL,
		name      TEXT    NOT NULL,
		hour      INTEGER NOT NULL, -- unix seconds, start of the UTC hour
		bytes_in  INTEGER NOT NULL DEFAULT 0,
		bytes_out INTEGER NOT NULL DEFAULT 0,
		estimated INTEGER NOT NULL DEFAULT 0, -- 1 if spread over a gap in polling
		PRIMARY KEY (agent, name, hour)
	) WITHOUT ROWID;
	CREATE INDEX traffic_hour ON traffic_hourly (agent, hour);`,

	// 2: admin users and login sessions
	`CREATE TABLE users (
		id            INTEGER PRIMARY KEY,
		username      TEXT    NOT NULL UNIQUE COLLATE NOCASE,
		password_hash TEXT    NOT NULL,
		created_at    INTEGER NOT NULL,
		password_changed_at INTEGER NOT NULL
	);
	CREATE TABLE login_sessions (
		token_hash  BLOB    PRIMARY KEY, -- sha256 of the cookie value; the value itself is never stored
		user_id     INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
		created_at  INTEGER NOT NULL,
		last_used   INTEGER NOT NULL,
		expires_at  INTEGER NOT NULL,   -- absolute limit
		ip          TEXT    NOT NULL DEFAULT '',
		user_agent  TEXT    NOT NULL DEFAULT ''
	) WITHOUT ROWID;
	CREATE INDEX login_sessions_user ON login_sessions (user_id);`,

	// 3: history is keyed by server id; the single server so far is "openvpn"
	`UPDATE sessions SET agent = 'openvpn' WHERE agent = 'default';
	UPDATE traffic_hourly SET agent = 'openvpn' WHERE agent = 'default';`,

	// 4: other hosts with an agent (their servers' history is keyed "<host>.<id>")
	`CREATE TABLE hosts (
		name        TEXT    PRIMARY KEY,
		url         TEXT    NOT NULL,
		token       TEXT    NOT NULL,
		fingerprint TEXT    NOT NULL,
		created_at  INTEGER NOT NULL
	) WITHOUT ROWID;`,

	// 5: one-time tokens nodes join with (only a hash is kept)
	`CREATE TABLE join_tokens (
		token_hash  BLOB    PRIMARY KEY,
		name        TEXT    NOT NULL DEFAULT '', -- the node it is for; '' = any
		created_at  INTEGER NOT NULL,
		expires_at  INTEGER NOT NULL,
		used_at     INTEGER
	) WITHOUT ROWID;`,

	// 6: settings changed in the UI (JSON values), e.g. the backup schedule
	`CREATE TABLE settings (
		key   TEXT PRIMARY KEY,
		value TEXT NOT NULL
	) WITHOUT ROWID;`,

	// 7: clients' email addresses (to send them their profile)
	`CREATE TABLE client_emails (
		agent  TEXT NOT NULL,
		client TEXT NOT NULL,
		email  TEXT NOT NULL,
		PRIMARY KEY (agent, client)
	) WITHOUT ROWID;`,

	// 8: OpenVPN reports a connection that has not authenticated yet (or
	// failed to) as "UNDEF"; such rows were stored as sessions before.
	`DELETE FROM sessions WHERE name IN ('UNDEF', '');
	DELETE FROM traffic_hourly WHERE name IN ('UNDEF', '');`,

	// 9: the clients whose online / offline changes are sent
	`CREATE TABLE IF NOT EXISTS client_notify (
		agent  TEXT NOT NULL,
		client TEXT NOT NULL,
		PRIMARY KEY (agent, client)
	) WITHOUT ROWID;`,

	// 10: when each server answered the history poll (it was up); the gaps
	// between spans are outages
	`CREATE TABLE IF NOT EXISTS server_up (
		agent TEXT    NOT NULL,
		start INTEGER NOT NULL, -- unix seconds
		end   INTEGER NOT NULL,
		PRIMARY KEY (agent, start)
	) WITHOUT ROWID;`,

	// 11: admin accounts with a role, one per person signing in with OIDC,
	// and how each session signed in (addColumns: ALTER TABLE cannot say
	// "if not exists")
	`CREATE UNIQUE INDEX IF NOT EXISTS users_oidc_subject ON users (oidc_subject) WHERE oidc_subject != '';`,

	// 12: the audit log: who did what, when and from where
	`CREATE TABLE IF NOT EXISTS audit (
		id       INTEGER PRIMARY KEY,
		time     INTEGER NOT NULL, -- unix seconds
		username TEXT    NOT NULL DEFAULT '',
		via      TEXT    NOT NULL DEFAULT '', -- password | oidc | token
		ip       TEXT    NOT NULL DEFAULT '',
		action   TEXT    NOT NULL,            -- e.g. cert.issue, login.failed
		server   TEXT    NOT NULL DEFAULT '',
		target   TEXT    NOT NULL DEFAULT ''
	);
	CREATE INDEX IF NOT EXISTS audit_time ON audit (time);`,

	// 13: connection attempts to the OpenVPN servers, counted per hour
	`CREATE TABLE IF NOT EXISTS attempts (
		server   TEXT    NOT NULL,
		hour     INTEGER NOT NULL, -- unix seconds, start of the UTC hour
		kind     TEXT    NOT NULL, -- connect | login | revoked | expired | cert | key | timeout | junk
		name     TEXT    NOT NULL DEFAULT '',
		ip       TEXT    NOT NULL DEFAULT '',
		detail   TEXT    NOT NULL DEFAULT '',
		count    INTEGER NOT NULL,
		first_at INTEGER NOT NULL,
		last_at  INTEGER NOT NULL,
		UNIQUE (server, hour, kind, name, ip)
	);
	CREATE INDEX IF NOT EXISTS attempts_last ON attempts (server, last_at);`,

	// 14: what an admin says about a client: a note, and whether it should
	// always be online
	`CREATE TABLE IF NOT EXISTS client_info (
		agent     TEXT    NOT NULL,
		client    TEXT    NOT NULL,
		note      TEXT    NOT NULL DEFAULT '',
		always_on INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY (agent, client)
	) WITHOUT ROWID;`,

	// 15: the people and places clients belong to, and what a server is for
	`CREATE TABLE IF NOT EXISTS owners (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		kind       TEXT    NOT NULL, -- person | place
		name       TEXT    NOT NULL COLLATE NOCASE UNIQUE,
		email      TEXT    NOT NULL DEFAULT '',
		note       TEXT    NOT NULL DEFAULT '',
		created_at INTEGER NOT NULL
	);
	CREATE TABLE IF NOT EXISTS owner_clients (
		agent    TEXT    NOT NULL,
		client   TEXT    NOT NULL,
		owner_id INTEGER NOT NULL REFERENCES owners (id) ON DELETE CASCADE,
		PRIMARY KEY (agent, client)
	) WITHOUT ROWID;
	CREATE INDEX IF NOT EXISTS owner_clients_owner ON owner_clients (owner_id);
	CREATE TABLE IF NOT EXISTS server_purpose (
		agent   TEXT NOT NULL PRIMARY KEY,
		purpose TEXT NOT NULL
	) WITHOUT ROWID;`,

	// 16: devices, which hold connections and belong to a person or place, and
	// what a node is for (node '': the web UI's own)
	`CREATE TABLE IF NOT EXISTS devices (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		name       TEXT    NOT NULL,
		comment    TEXT    NOT NULL DEFAULT '',
		owner_id   INTEGER REFERENCES owners (id) ON DELETE SET NULL,
		created_at INTEGER NOT NULL
	);
	CREATE INDEX IF NOT EXISTS devices_owner ON devices (owner_id);
	CREATE TABLE IF NOT EXISTS device_clients (
		agent     TEXT    NOT NULL,
		client    TEXT    NOT NULL,
		device_id INTEGER NOT NULL REFERENCES devices (id) ON DELETE CASCADE,
		PRIMARY KEY (agent, client)
	) WITHOUT ROWID;
	CREATE INDEX IF NOT EXISTS device_clients_device ON device_clients (device_id);
	CREATE TABLE IF NOT EXISTS node_info (
		node        TEXT NOT NULL PRIMARY KEY,
		description TEXT NOT NULL
	) WITHOUT ROWID;`,

	// 17: where nodes, owners and devices are on the map, when that is not
	// found by IP address (item: a node's name, an owner's or device's id)
	`CREATE TABLE IF NOT EXISTS locations (
		kind TEXT NOT NULL, -- node | owner | device
		item TEXT NOT NULL,
		mode TEXT NOT NULL, -- set | hidden
		lat  REAL NOT NULL DEFAULT 0,
		lon  REAL NOT NULL DEFAULT 0,
		name TEXT NOT NULL DEFAULT '',
		PRIMARY KEY (kind, item)
	) WITHOUT ROWID;`,

	// 18: addresses a session had before its real_address (a phone that went
	// from Wi-Fi to mobile data while connected), each until it changed
	`CREATE TABLE IF NOT EXISTS session_moves (
		session_id INTEGER NOT NULL REFERENCES sessions (id) ON DELETE CASCADE,
		until      INTEGER NOT NULL, -- unix seconds
		address    TEXT    NOT NULL,
		PRIMARY KEY (session_id, until)
	) WITHOUT ROWID;`,

	// 19: for "when was each client last here" and reconnect loops, which
	// read the whole history without them
	`CREATE INDEX IF NOT EXISTS sessions_client_seen ON sessions (agent, name, last_seen);
	CREATE INDEX IF NOT EXISTS attempts_name ON attempts (server, kind, name, last_at);`,

	// 20: server groups: OpenVPN servers on several nodes with the same
	// clients. main has the CA; the members follow it
	`CREATE TABLE IF NOT EXISTS server_groups (
		id          INTEGER PRIMARY KEY AUTOINCREMENT,
		name        TEXT NOT NULL,
		main        TEXT NOT NULL UNIQUE, -- server id
		changed_at  INTEGER NOT NULL DEFAULT 0, -- last server added: older profiles do not know it
		old_clients TEXT NOT NULL DEFAULT '[]'  -- clients that had a profile then
	);
	CREATE TABLE IF NOT EXISTS group_members (
		id        INTEGER PRIMARY KEY AUTOINCREMENT,
		group_id  INTEGER NOT NULL REFERENCES server_groups (id) ON DELETE CASCADE,
		server    TEXT NOT NULL UNIQUE,
		remote    TEXT NOT NULL, -- its line in the client template
		hash      TEXT NOT NULL DEFAULT '', -- the state it has
		synced_at INTEGER NOT NULL DEFAULT 0,
		revoked   TEXT NOT NULL DEFAULT '[]' -- serials it refuses
	);`,

	// 21: how the client scripts went (node '': the web UI's own)
	`CREATE TABLE IF NOT EXISTS script_runs (
		id     INTEGER PRIMARY KEY AUTOINCREMENT,
		node   TEXT    NOT NULL,
		script TEXT    NOT NULL,
		time   INTEGER NOT NULL, -- unix seconds
		event  TEXT    NOT NULL, -- online | offline | test
		server TEXT    NOT NULL,
		name   TEXT    NOT NULL, -- of the client
		ok     INTEGER NOT NULL,
		error  TEXT    NOT NULL,
		output TEXT    NOT NULL,
		millis INTEGER NOT NULL
	);
	CREATE INDEX IF NOT EXISTS script_runs_script ON script_runs (node, script, id);`,
}

// addColumns are added before a migration's SQL runs (only the missing
// ones, so a migration can run again), by migration number.
var addColumns = map[int][][3]string{ // table, column, definition
	11: {
		{"users", "role", "TEXT NOT NULL DEFAULT 'admin'"},   // admin | viewer
		{"users", "source", "TEXT NOT NULL DEFAULT 'local'"}, // local | oidc
		{"users", "oidc_subject", "TEXT NOT NULL DEFAULT ''"},
		{"users", "disabled", "INTEGER NOT NULL DEFAULT 0"},
		{"users", "last_login_at", "INTEGER NOT NULL DEFAULT 0"},
		{"users", "last_login_ip", "TEXT NOT NULL DEFAULT ''"},
		{"users", "last_login_via", "TEXT NOT NULL DEFAULT ''"},
		{"login_sessions", "via", "TEXT NOT NULL DEFAULT 'password'"},
	},
}

func addMissingColumns(ctx context.Context, tx *sql.Tx, cols [][3]string) error {
	for _, c := range cols {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_table_info(?) WHERE name = ?`, c[0], c[1]).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			if _, err := tx.ExecContext(ctx, `ALTER TABLE `+c[0]+` ADD COLUMN `+c[1]+` `+c[2]); err != nil {
				return err
			}
		}
	}
	return nil
}

func (db *DB) migrate(ctx context.Context) error {
	if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_version (version INTEGER NOT NULL)`); err != nil {
		return err
	}
	var v int
	err := db.QueryRowContext(ctx, `SELECT COALESCE(MAX(version), 0) FROM schema_version`).Scan(&v)
	if err != nil {
		return err
	}
	if v > len(migrations) {
		return fmt.Errorf("database schema version %d is newer than this trapdoor (%d)", v, len(migrations))
	}
	for i := v; i < len(migrations); i++ {
		tx, err := db.BeginTx(ctx, nil) // IMMEDIATE (_txlock): one process at a time
		if err != nil {
			return err
		}
		// Another process (e.g. "trapdoor user add" while web starts) may
		// have applied it since the version was read.
		var done int
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(version), 0) FROM schema_version`).Scan(&done); err != nil {
			_ = tx.Rollback()
			return err
		}
		if done > i {
			_ = tx.Rollback()
			continue
		}
		if err := addMissingColumns(ctx, tx, addColumns[i+1]); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("migration %d: %w", i+1, err)
		}
		if _, err := tx.ExecContext(ctx, migrations[i]); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("migration %d: %w", i+1, err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_version (version) VALUES (?)`, i+1); err != nil {
			_ = tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

// Host is another host's agent, as stored.
type Host struct {
	Name, URL, Token, Fingerprint string
}

// Hosts lists the hosts by name.
func (db *DB) Hosts(ctx context.Context) ([]Host, error) {
	rows, err := db.QueryContext(ctx, `SELECT name, url, token, fingerprint FROM hosts ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Host
	for rows.Next() {
		var h Host
		if err := rows.Scan(&h.Name, &h.URL, &h.Token, &h.Fingerprint); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// SaveHost adds a host or replaces the one with the same name.
func (db *DB) SaveHost(ctx context.Context, h Host, now int64) error {
	_, err := db.ExecContext(ctx, `INSERT INTO hosts (name, url, token, fingerprint, created_at) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (name) DO UPDATE SET url = excluded.url, token = excluded.token, fingerprint = excluded.fingerprint`,
		h.Name, h.URL, h.Token, h.Fingerprint, now)
	return err
}

// RemoveHost deletes a host; its servers' history stays.
func (db *DB) RemoveHost(ctx context.Context, name string) (bool, error) {
	res, err := db.ExecContext(ctx, `DELETE FROM hosts WHERE name = ?`, name)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// Snapshot writes a consistent copy of the database to a new file next to
// it (the web container's root is read-only) and returns its path; the
// caller removes it.
func (db *DB) Snapshot(ctx context.Context) (string, error) {
	f, err := os.CreateTemp(filepath.Dir(db.path), ".snapshot-*.db")
	if err != nil {
		return "", err
	}
	tmp := f.Name()
	_ = f.Close()
	_ = os.Remove(tmp) // VACUUM INTO wants a new file
	if _, err := db.ExecContext(ctx, `VACUUM INTO ?`, tmp); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	return tmp, nil
}

// CreateJoinToken keeps a new join token's hash.
func (db *DB) CreateJoinToken(ctx context.Context, hash []byte, name string, now, expires int64) error {
	_, err := db.ExecContext(ctx, `INSERT INTO join_tokens (token_hash, name, created_at, expires_at) VALUES (?, ?, ?, ?)`,
		hash, name, now, expires)
	return err
}

// JoinTokenFor reports whether hash is an unused, unexpired token for a
// node called name (or for any name).
func (db *DB) JoinTokenFor(ctx context.Context, hash []byte, name string, now int64) (bool, error) {
	var n int
	err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM join_tokens WHERE token_hash = ? AND used_at IS NULL
		AND expires_at > ? AND (name = '' OR name = ?)`, hash, now, name).Scan(&n)
	return n > 0, err
}

// UseJoinToken marks a token used; false when it was used meanwhile.
func (db *DB) UseJoinToken(ctx context.Context, hash []byte, now int64) (bool, error) {
	res, err := db.ExecContext(ctx, `UPDATE join_tokens SET used_at = ? WHERE token_hash = ? AND used_at IS NULL`, now, hash)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// Setting reads the JSON setting key into v; false when it is not set.
func (db *DB) Setting(ctx context.Context, key string, v any) (bool, error) {
	var raw string
	err := db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, json.Unmarshal([]byte(raw), v)
}

// SetSetting stores v as JSON under key.
func (db *DB) SetSetting(ctx context.Context, key string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES (?, ?)
		ON CONFLICT (key) DO UPDATE SET value = excluded.value`, key, string(b))
	return err
}

// ClientEmails are the email addresses of a server's clients (client → email).
func (db *DB) ClientEmails(ctx context.Context, agent string) (map[string]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT client, email FROM client_emails WHERE agent = ?`, agent)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]string{}
	for rows.Next() {
		var c, e string
		if err := rows.Scan(&c, &e); err != nil {
			return nil, err
		}
		out[c] = e
	}
	return out, rows.Err()
}

// SetClientEmail stores a client's email address; empty removes it.
func (db *DB) SetClientEmail(ctx context.Context, agent, client, email string) error {
	if email == "" {
		_, err := db.ExecContext(ctx, `DELETE FROM client_emails WHERE agent = ? AND client = ?`, agent, client)
		return err
	}
	_, err := db.ExecContext(ctx, `INSERT INTO client_emails (agent, client, email) VALUES (?, ?, ?)
		ON CONFLICT (agent, client) DO UPDATE SET email = excluded.email`, agent, client, email)
	return err
}

// ClientInfo is what an admin says about a client.
type ClientInfo struct {
	Note     string `json:"note"`
	AlwaysOn bool   `json:"always_on"` // it should always be online, e.g. a router
}

// ClientInfos are the clients of a server with a note or marked always on.
func (db *DB) ClientInfos(ctx context.Context, agent string) (map[string]ClientInfo, error) {
	rows, err := db.QueryContext(ctx, `SELECT client, note, always_on FROM client_info WHERE agent = ?`, agent)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]ClientInfo{}
	for rows.Next() {
		var c string
		var i ClientInfo
		if err := rows.Scan(&c, &i.Note, &i.AlwaysOn); err != nil {
			return nil, err
		}
		out[c] = i
	}
	return out, rows.Err()
}

// SetClientInfo changes a client's note and / or mark; nil keeps the value.
func (db *DB) SetClientInfo(ctx context.Context, agent, client string, note *string, alwaysOn *bool) error {
	if _, err := db.ExecContext(ctx, `INSERT INTO client_info (agent, client, note, always_on) VALUES (?1, ?2, COALESCE(?3, ''), COALESCE(?4, 0))
		ON CONFLICT (agent, client) DO UPDATE SET note = COALESCE(?3, note), always_on = COALESCE(?4, always_on)`,
		agent, client, note, alwaysOn); err != nil {
		return err
	}
	_, err := db.ExecContext(ctx, `DELETE FROM client_info WHERE agent = ? AND client = ? AND note = '' AND always_on = 0`, agent, client)
	return err
}

// ClientNotify returns the clients whose online / offline changes are sent,
// by server id and client name; agent "" returns every server.
func (db *DB) ClientNotify(ctx context.Context, agent string) (map[string]map[string]bool, error) {
	q := `SELECT agent, client FROM client_notify`
	args := []any{}
	if agent != "" {
		q += ` WHERE agent = ?`
		args = append(args, agent)
	}
	rows, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]map[string]bool{}
	for rows.Next() {
		var a, c string
		if err := rows.Scan(&a, &c); err != nil {
			return nil, err
		}
		if out[a] == nil {
			out[a] = map[string]bool{}
		}
		out[a][c] = true
	}
	return out, rows.Err()
}

// SetClientNotify turns a client's online / offline messages on or off.
func (db *DB) SetClientNotify(ctx context.Context, agent, client string, on bool) error {
	if !on {
		_, err := db.ExecContext(ctx, `DELETE FROM client_notify WHERE agent = ? AND client = ?`, agent, client)
		return err
	}
	_, err := db.ExecContext(ctx, `INSERT INTO client_notify (agent, client) VALUES (?, ?) ON CONFLICT DO NOTHING`, agent, client)
	return err
}

// Presence is a client with an open session (connected now, as far as the
// history knows).
type Presence struct {
	Agent, Name string
	Since       time.Time
	From        string // real address
}

// Online lists the clients with an open session, one row per client (the
// latest session).
func (db *DB) Online(ctx context.Context) ([]Presence, error) {
	rows, err := db.QueryContext(ctx, `SELECT agent, name, MAX(connected_at), real_address
		FROM sessions WHERE disconnected_at IS NULL GROUP BY agent, name`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Presence
	for rows.Next() {
		var p Presence
		var since int64
		if err := rows.Scan(&p.Agent, &p.Name, &since, &p.From); err != nil {
			return nil, err
		}
		p.Since = time.Unix(since, 0).UTC()
		out = append(out, p)
	}
	return out, rows.Err()
}

// LastDisconnect is when a client's latest closed session ended (zero if none).
func (db *DB) LastDisconnect(ctx context.Context, agent, name string) (time.Time, error) {
	var ts sql.NullInt64
	err := db.QueryRowContext(ctx, `SELECT MAX(disconnected_at) FROM sessions WHERE agent = ? AND name = ?`, agent, name).Scan(&ts)
	if err != nil || !ts.Valid {
		return time.Time{}, err
	}
	return time.Unix(ts.Int64, 0).UTC(), nil
}

// Usage is each client's traffic (both directions) of a server in the
// hours that start at or after since (unix seconds).
func (db *DB) Usage(ctx context.Context, agent string, since int64) (map[string]int64, error) {
	rows, err := db.QueryContext(ctx, `SELECT name, SUM(bytes_in + bytes_out) FROM traffic_hourly
		WHERE agent = ? AND hour >= ? GROUP BY name`, agent, since)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]int64{}
	for rows.Next() {
		var name string
		var n int64
		if err := rows.Scan(&name, &n); err != nil {
			return nil, err
		}
		out[name] = n
	}
	return out, rows.Err()
}

// InOut is traffic as the server sees it: In received from the client
// (its upload), Out sent to it (its download).
type InOut struct {
	In  int64 `json:"in"`
	Out int64 `json:"out"`
}

// UsageInOut is each client's traffic of a server in the hours that start
// at or after since, by direction.
func (db *DB) UsageInOut(ctx context.Context, agent string, since int64) (map[string]InOut, error) {
	rows, err := db.QueryContext(ctx, `SELECT name, SUM(bytes_in), SUM(bytes_out) FROM traffic_hourly
		WHERE agent = ? AND hour >= ? GROUP BY name`, agent, since)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]InOut{}
	for rows.Next() {
		var name string
		var v InOut
		if err := rows.Scan(&name, &v.In, &v.Out); err != nil {
			return nil, err
		}
		out[name] = v
	}
	return out, rows.Err()
}
