package history

import (
	"context"
	"testing"
	"time"
)

func TestOverviewSeries(t *testing.T) {
	loc, err := time.LoadLocation("Europe/Kyiv")
	if err != nil {
		t.Skip(err)
	}
	e := newEnv(t, time.Now())
	add := func(agent, name string, at time.Time, in, out int64) {
		t.Helper()
		if _, err := e.db.Exec(`INSERT INTO traffic_hourly (agent, name, hour, bytes_in, bytes_out) VALUES (?, ?, ?, ?, ?)`, agent, name, at.Unix(), in, out); err != nil {
			t.Fatal(err)
		}
	}
	day := func(m time.Month, d, h int) time.Time { return time.Date(2026, m, d, h, 0, 0, 0, loc) }
	add("openvpn", "a", day(10, 1, 0), 1, 2) // the month's first local hour
	add("openvpn", "b", day(10, 1, 0), 10, 20)
	add("openvpn", "a", day(10, 25, 23), 100, 200) // 25 hours long: the clock goes back
	add("nas.wg0", "c", day(10, 20, 12), 5, 5)
	add("openvpn", "a", day(9, 30, 23), 1000, 1000) // the month before
	add("openvpn", "a", day(10, 27, 0), 1000, 1000) // the day after

	o, err := e.stat.Overview(context.Background(), day(10, 1, 0), day(10, 26, 0), loc)
	if err != nil {
		t.Fatal(err)
	}
	if o.Step != "day" || o.Slots != 31 || o.Total != (Traffic{Upload: 116, Download: 227}) {
		t.Errorf("the month: %+v", o)
	}
	s := o.Servers["openvpn"].Series
	if len(s) != 26 || s[0] != 33 || s[24] != 300 || o.Servers["nas.wg0"].Series[19] != 10 {
		t.Errorf("per day: %+v", o.Servers)
	}

	o, err = e.stat.Overview(context.Background(), day(10, 25, 0), day(10, 25, 0), loc)
	if err != nil {
		t.Fatal(err)
	}
	if s := o.Servers["openvpn"].Series; o.Step != "hour" || o.Slots != 25 || len(s) != 25 || s[24] != 300 {
		t.Errorf("the day the clock goes back: %+v", o)
	}
}
