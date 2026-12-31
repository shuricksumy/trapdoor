package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

const (
	// AttemptsKeep is how long connection attempts are kept.
	AttemptsKeep = 90 * 24 * time.Hour
	// attemptsMax rows of refused attempts are kept per server: a scan from
	// many addresses must not fill the database.
	attemptsMax = 5000
	// loopPerHour connections of one client within an hour are a reconnect
	// loop.
	loopPerHour = 20
	// kindConnect is api.ConnOK, kindLost api.ConnLost: neither is a refused
	// attempt.
	kindConnect = "connect"
	kindLost    = "lost"
)

// Attempt is one connection attempt to record.
type Attempt struct {
	Time                   time.Time
	Kind, Name, IP, Detail string
}

// AttemptRow counts equal attempts: same kind, client and address.
type AttemptRow struct {
	Kind   string    `json:"kind"`
	Name   string    `json:"name,omitempty"`
	IP     string    `json:"ip"`
	Detail string    `json:"detail,omitempty"`
	Count  int       `json:"count"`
	First  time.Time `json:"first"`
	Last   time.Time `json:"last"`
}

// ReconnectLoop is a client that connected again and again.
type ReconnectLoop struct {
	Name  string    `json:"name"`
	Count int       `json:"count"` // connections in the busy hours
	IPs   []string  `json:"ips"`
	First time.Time `json:"first"`
	Last  time.Time `json:"last"`
}

// AddAttempts records attempts, counted per hour, and drops old ones.
func (db *DB) AddAttempts(ctx context.Context, server string, list []Attempt, now time.Time) error {
	if len(list) == 0 {
		return nil
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, a := range list {
		t := a.Time.Unix()
		if _, err := tx.ExecContext(ctx, `INSERT INTO attempts (server, hour, kind, name, ip, detail, count, first_at, last_at)
			VALUES (?1, ?2, ?3, ?4, ?5, ?6, 1, ?7, ?7)
			ON CONFLICT (server, hour, kind, name, ip) DO UPDATE SET count = count + 1, detail = excluded.detail,
				first_at = MIN(first_at, excluded.first_at), last_at = MAX(last_at, excluded.last_at)`,
			server, t-t%3600, a.Kind, a.Name, a.IP, a.Detail, t); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM attempts WHERE hour < ?`, now.Add(-AttemptsKeep).Unix()); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM attempts WHERE rowid IN (
		SELECT rowid FROM attempts WHERE server = ? AND kind NOT IN (?, ?) ORDER BY last_at DESC LIMIT -1 OFFSET ?)`,
		server, kindConnect, kindLost, attemptsMax); err != nil {
		return err
	}
	return tx.Commit()
}

// LastAttempt is when the newest recorded attempt was (zero: none).
func (db *DB) LastAttempt(ctx context.Context, server string) (time.Time, error) {
	var t sql.NullInt64
	err := db.QueryRowContext(ctx, `SELECT MAX(last_at) FROM attempts WHERE server = ?`, server).Scan(&t)
	if err != nil || !t.Valid {
		return time.Time{}, err
	}
	return time.Unix(t.Int64, 0).UTC(), nil
}

// FailedAttempts returns the refused attempts (and other trouble) since
// from, newest first.
func (db *DB) FailedAttempts(ctx context.Context, server string, from time.Time) ([]AttemptRow, error) {
	return db.attemptRows(ctx, `SELECT kind, name, ip, MAX(detail), SUM(count), MIN(first_at), MAX(last_at) AS last
		FROM attempts WHERE server = ? AND kind NOT IN (?, ?) AND last_at >= ? GROUP BY kind, name, ip ORDER BY last DESC, name, ip LIMIT 1000`,
		server, kindConnect, kindLost, from.Unix())
}

// ClientAttempts returns everything recorded for one client since from, of
// every kind, newest first.
func (db *DB) ClientAttempts(ctx context.Context, server, name string, from time.Time) ([]AttemptRow, error) {
	return db.attemptRows(ctx, `SELECT kind, name, ip, MAX(detail), SUM(count), MIN(first_at), MAX(last_at) AS last
		FROM attempts WHERE server = ? AND name = ? AND last_at >= ? GROUP BY kind, ip ORDER BY last DESC, ip LIMIT 1000`,
		server, name, from.Unix())
}

// LastDetail is the detail of a client's latest attempt of a kind: for a
// connect, the device it reported.
func (db *DB) LastDetail(ctx context.Context, server, name, kind string) (string, error) {
	var d string
	err := db.QueryRowContext(ctx, `SELECT detail FROM attempts WHERE server = ? AND name = ? AND kind = ? ORDER BY last_at DESC LIMIT 1`,
		server, name, kind).Scan(&d)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return d, err
}

// RefusedNames returns the names that were refused since from and did not
// connect afterwards, each with its latest refusal, the latest first. count is
// the number of refusals since it last connected.
func (db *DB) RefusedNames(ctx context.Context, server string, from time.Time, kinds []string) ([]AttemptRow, error) {
	args := []any{server, kindConnect, from.Unix()}
	for _, k := range kinds {
		args = append(args, k)
	}
	return db.attemptRows(ctx, `WITH ok AS (SELECT name, MAX(last_at) AS at FROM attempts WHERE server = ?1 AND kind = ?2 GROUP BY name),
		bad AS (SELECT a.* FROM attempts a LEFT JOIN ok ON ok.name = a.name
			WHERE a.server = ?1 AND a.name != '' AND a.last_at >= ?3 AND a.last_at > COALESCE(ok.at, 0) AND a.kind IN (?`+strings.Repeat(", ?", len(kinds)-1)+`))
		SELECT kind, name, ip, detail, (SELECT SUM(count) FROM bad b WHERE b.name = bad.name),
			(SELECT MIN(first_at) FROM bad b WHERE b.name = bad.name), MAX(last_at) AS last
		FROM bad GROUP BY name ORDER BY last DESC, name LIMIT 200`, args...)
}

func (db *DB) attemptRows(ctx context.Context, query string, args ...any) ([]AttemptRow, error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []AttemptRow{}
	for rows.Next() {
		var a AttemptRow
		var first, last int64
		if err := rows.Scan(&a.Kind, &a.Name, &a.IP, &a.Detail, &a.Count, &first, &last); err != nil {
			return nil, err
		}
		a.First, a.Last = time.Unix(first, 0).UTC(), time.Unix(last, 0).UTC()
		out = append(out, a)
	}
	return out, rows.Err()
}

const loopsQuery = `WITH busy AS (
		SELECT name, hour FROM attempts WHERE server = ?1 AND kind = ?2 AND name != '' AND last_at >= ?3
		GROUP BY name, hour HAVING SUM(count) >= ?4)
	SELECT name, SUM(count), GROUP_CONCAT(DISTINCT ip), MIN(first_at), MAX(last_at) AS last
	FROM attempts JOIN busy USING (name, hour) WHERE server = ?1 AND kind = ?2 GROUP BY name ORDER BY last DESC, name`

// ReconnectLoops returns the clients that connected loopPerHour times or more
// within an hour since from, the latest first.
func (db *DB) ReconnectLoops(ctx context.Context, server string, from time.Time) ([]ReconnectLoop, error) {
	rows, err := db.QueryContext(ctx, loopsQuery,
		server, kindConnect, from.Unix(), loopPerHour)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []ReconnectLoop{}
	for rows.Next() {
		var l ReconnectLoop
		var ips string
		var first, last int64
		if err := rows.Scan(&l.Name, &l.Count, &ips, &first, &last); err != nil {
			return nil, err
		}
		l.IPs = strings.Split(ips, ",")
		l.First, l.Last = time.Unix(first, 0).UTC(), time.Unix(last, 0).UTC()
		out = append(out, l)
	}
	return out, rows.Err()
}

// KnownName: the server has sessions or connection attempts with this name.
func (db *DB) KnownName(ctx context.Context, server, name string) (bool, error) {
	var ok bool
	err := db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM sessions WHERE agent = ?1 AND name = ?2)
		OR EXISTS (SELECT 1 FROM attempts WHERE server = ?1 AND name = ?2)`, server, name).Scan(&ok)
	return ok, err
}
