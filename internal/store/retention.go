package store

import (
	"context"
	"time"
)

// HistoryCount is how much connection history is older than a point in time:
// closed sessions, hourly traffic rows per client and connection attempts.
type HistoryCount struct {
	Sessions int64 `json:"sessions"`
	Hours    int64 `json:"hours"`
	Attempts int64 `json:"attempts"`
}

// Rows of history older than before: sessions that ended before it (open
// ones stay, however old), traffic hours and attempt hours that began
// before it.
var historyOlder = []struct{ table, where string }{
	{"sessions", `disconnected_at IS NOT NULL AND disconnected_at < ?`},
	{"traffic_hourly", `hour < ?`},
	{"attempts", `hour < ?`},
}

// HistoryOlder counts what DeleteHistory(before) would delete.
func (db *DB) HistoryOlder(ctx context.Context, before time.Time) (HistoryCount, error) {
	var n [3]int64
	for i, t := range historyOlder {
		if err := db.QueryRowContext(ctx, `SELECT count(*) FROM `+t.table+` WHERE `+t.where, before.Unix()).Scan(&n[i]); err != nil {
			return HistoryCount{}, err
		}
	}
	return HistoryCount{Sessions: n[0], Hours: n[1], Attempts: n[2]}, nil
}

// DeleteHistory deletes the history older than before in one transaction.
func (db *DB) DeleteHistory(ctx context.Context, before time.Time) (HistoryCount, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return HistoryCount{}, err
	}
	defer func() { _ = tx.Rollback() }()
	var n [3]int64
	for i, t := range historyOlder {
		res, err := tx.ExecContext(ctx, `DELETE FROM `+t.table+` WHERE `+t.where, before.Unix())
		if err != nil {
			return HistoryCount{}, err
		}
		if n[i], err = res.RowsAffected(); err != nil {
			return HistoryCount{}, err
		}
	}
	// They name clients too; at most maxScriptRuns per script, so not counted.
	if _, err := tx.ExecContext(ctx, `DELETE FROM script_runs WHERE time < ?`, before.Unix()); err != nil {
		return HistoryCount{}, err
	}
	return HistoryCount{Sessions: n[0], Hours: n[1], Attempts: n[2]}, tx.Commit()
}
