package store

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// Every table with something set per client must be cleaned when the client
// or its server is deleted.
func TestForgetCoversEveryTable(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "td.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	rows, err := db.QueryContext(ctx, `SELECT m.name FROM sqlite_master m JOIN pragma_table_info(m.name) c
		WHERE m.type = 'table' AND c.name = 'client' ORDER BY m.name`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var got []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			t.Fatal(err)
		}
		got = append(got, n)
	}
	want := slices.Sorted(slices.Values(clientTables))
	if !slices.Equal(got, want) {
		t.Errorf("tables with a client: %v, cleaned: %v", got, want)
	}
}

// The pages that are read every few seconds must not scan the history.
func TestHistoryIndexes(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "td.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	for q, index := range map[string]string{
		lastSeenQuery: "COVERING INDEX sessions_client_seen",
		loopsQuery:    "INDEX attempts_name",
	} {
		args := []any{}
		if q == loopsQuery {
			args = []any{"openvpn", kindConnect, time.Now().Unix(), loopPerHour}
		}
		rows, err := db.QueryContext(ctx, "EXPLAIN QUERY PLAN "+q, args...)
		if err != nil {
			t.Fatal(err)
		}
		var plan []string
		for rows.Next() {
			var id, parent, x int
			var detail string
			if err := rows.Scan(&id, &parent, &x, &detail); err != nil {
				t.Fatal(err)
			}
			plan = append(plan, detail)
		}
		_ = rows.Close()
		if p := strings.Join(plan, "; "); !strings.Contains(p, index) {
			t.Errorf("%s\nplan: %s\nwant %s", q, p, index)
		}
	}
}
