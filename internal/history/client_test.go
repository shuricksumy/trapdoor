package history

import (
	"context"
	"testing"
	"time"
)

func TestClientRecord(t *testing.T) {
	ctx := context.Background()
	t0 := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	e := newEnv(t, t0)
	add := func(name, addr string, id int, from time.Time, d time.Duration) {
		t.Helper()
		if _, err := e.db.ExecContext(ctx, `INSERT INTO sessions (agent, name, client_id, real_address, connected_at, last_seen, disconnected_at)
			VALUES ('default', ?, ?, ?, ?, ?, ?)`, name, id, addr, from.Unix(), from.Add(d).Unix(), from.Add(d).Unix()); err != nil {
			t.Fatal(err)
		}
	}
	add("anna", "203.0.113.5:1000", 1, t0, time.Hour)
	add("anna", "udp4:203.0.113.5:2000", 2, t0.Add(48*time.Hour), time.Hour)
	add("anna", "tcp4-server:198.51.100.7:3000", 3, t0.Add(72*time.Hour), time.Hour)
	add("bob", "192.0.2.1:1", 4, t0, time.Hour)
	for i, agent := range []string{"default", "default", "other"} {
		if _, err := e.db.ExecContext(ctx, `INSERT INTO traffic_hourly (agent, name, hour, bytes_in, bytes_out) VALUES (?, 'anna', ?, 10, 20)`,
			agent, t0.Add(time.Duration(i)*time.Hour).Unix()); err != nil {
			t.Fatal(err)
		}
	}

	r, err := e.stat.Client(ctx, "anna")
	if err != nil {
		t.Fatal(err)
	}
	if r.Sessions != 3 || r.Total != (Traffic{Upload: 20, Download: 40}) || !r.FirstSeen.Equal(t0) || !r.LastSeen.Equal(t0.Add(73*time.Hour)) {
		t.Errorf("record: %+v", r)
	}
	if len(r.Addresses) != 2 || r.Addresses[0].IP != "198.51.100.7" || r.Addresses[1].IP != "203.0.113.5" || r.Addresses[1].Sessions != 2 {
		t.Errorf("addresses, the latest first, ports aside: %+v", r.Addresses)
	}

	r, err = e.stat.Client(ctx, "new")
	if err != nil || r.FirstSeen != nil || r.Sessions != 0 || r.Addresses == nil {
		t.Errorf("a client that never connected: %+v, %v", r, err)
	}
}
