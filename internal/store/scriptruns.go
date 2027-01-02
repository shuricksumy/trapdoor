package store

import (
	"context"
	"time"
)

// maxScriptRuns are kept per script.
const maxScriptRuns = 50

// ScriptRun is one run of a client script.
type ScriptRun struct {
	ID     int64     `json:"id"`
	Node   string    `json:"-"`
	Script string    `json:"-"`
	Time   time.Time `json:"time"`
	Event  string    `json:"event"` // online | offline | test
	Server string    `json:"server"`
	Client string    `json:"client"`
	OK     bool      `json:"ok"`
	Error  string    `json:"error,omitempty"`
	Output string    `json:"output,omitempty"`
	Millis int64     `json:"millis"`
}

// AddScriptRun notes a run and drops the script's oldest ones.
func (db *DB) AddScriptRun(ctx context.Context, r ScriptRun) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `INSERT INTO script_runs (node, script, time, event, server, name, ok, error, output, millis)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, r.Node, r.Script, r.Time.Unix(), r.Event, r.Server, r.Client, r.OK, r.Error, r.Output, r.Millis); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM script_runs WHERE node = ? AND script = ? AND id NOT IN
		(SELECT id FROM script_runs WHERE node = ? AND script = ? ORDER BY id DESC LIMIT ?)`, r.Node, r.Script, r.Node, r.Script, maxScriptRuns); err != nil {
		return err
	}
	return tx.Commit()
}

// ScriptRuns are a node's runs by script, the latest first.
func (db *DB) ScriptRuns(ctx context.Context, node string) (map[string][]ScriptRun, error) {
	rows, err := db.QueryContext(ctx, `SELECT id, script, time, event, server, name, ok, error, output, millis
		FROM script_runs WHERE node = ? ORDER BY id DESC`, node)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string][]ScriptRun{}
	for rows.Next() {
		r := ScriptRun{Node: node}
		var ts int64
		if err := rows.Scan(&r.ID, &r.Script, &ts, &r.Event, &r.Server, &r.Client, &r.OK, &r.Error, &r.Output, &r.Millis); err != nil {
			return nil, err
		}
		r.Time = time.Unix(ts, 0).UTC()
		out[r.Script] = append(out[r.Script], r)
	}
	return out, rows.Err()
}

// ForgetScriptRuns drops a deleted script's runs; script "" = all of the node.
func (db *DB) ForgetScriptRuns(ctx context.Context, node, script string) error {
	_, err := db.ExecContext(ctx, `DELETE FROM script_runs WHERE node = ? AND (? = '' OR script = ?)`, node, script, script)
	return err
}

// Visit is what a client did since it came online: its VPN address and the
// bytes the server received from it and sent to it.
type Visit struct {
	Address string
	In, Out int64
}

// VisitSince sums a client's sessions that began at or after since.
func (db *DB) VisitSince(ctx context.Context, k ClientKey, since time.Time) (Visit, error) {
	var v Visit
	err := db.QueryRowContext(ctx, `SELECT COALESCE(SUM(bytes_in), 0), COALESCE(SUM(bytes_out), 0), COALESCE((SELECT virtual_address FROM sessions
		WHERE agent = ?1 AND name = ?2 AND virtual_address != '' ORDER BY connected_at DESC LIMIT 1), '')
		FROM sessions WHERE agent = ?1 AND name = ?2 AND connected_at >= ?3`, k.Server, k.Name, since.Unix()).Scan(&v.In, &v.Out, &v.Address)
	return v, err
}
