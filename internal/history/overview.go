package history

import (
	"context"
	"time"
)

// Overview is the traffic of every server on every node in a range of days.
type Overview struct {
	From     string                   `json:"from"`
	To       string                   `json:"to"`
	TimeZone string                   `json:"time_zone"`
	Step     string                   `json:"step"`  // of the series: "hour" (a single day) or "day"
	Slots    int                      `json:"slots"` // steps in the whole day or month, for the width of a chart
	Total    Traffic                  `json:"total"`
	Servers  map[string]ServerTraffic `json:"servers"` // by server id; without traffic: missing
}

// ServerTraffic is one server's part of an Overview.
type ServerTraffic struct {
	Traffic
	Series []int64 `json:"series"` // bytes both ways per step, from the start of the range
}

// Overview sums the recorded traffic from from to to (dates in loc, both
// included). It needs no agent, so a node that does not answer counts too.
func (s *Stats) Overview(ctx context.Context, from, to time.Time, loc *time.Location) (Overview, error) {
	start, end := midnight(from, loc), midnight(to, loc).AddDate(0, 0, 1)
	o := Overview{
		From: start.Format(time.DateOnly), To: end.AddDate(0, 0, -1).Format(time.DateOnly),
		TimeZone: loc.String(), Step: "day", Servers: map[string]ServerTraffic{},
	}
	var steps int
	slot := map[string]int{} // date → its place in the series
	if o.From == o.To {
		o.Step = "hour"
		steps = int(end.Sub(start) / time.Hour) // 23 or 25 when the clock changes
		o.Slots = steps
	} else {
		for d := start; d.Before(end); d = d.AddDate(0, 0, 1) {
			slot[label(d, GroupDay)] = steps
			steps++
		}
		o.Slots = max(steps, start.AddDate(0, 1, -start.Day()).Day())
	}

	rows, err := s.DB.QueryContext(ctx, `SELECT agent, hour, SUM(bytes_in), SUM(bytes_out) FROM traffic_hourly
		WHERE hour >= ? AND hour < ? GROUP BY agent, hour`, start.Unix(), end.Unix())
	if err != nil {
		return Overview{}, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id string
		var hour, in, out int64
		if err := rows.Scan(&id, &hour, &in, &out); err != nil {
			return Overview{}, err
		}
		i := int((hour - start.Unix()) / 3600)
		if o.Step == "day" {
			i = slot[label(time.Unix(hour, 0).In(loc), GroupDay)]
		}
		t := o.Servers[id]
		if t.Series == nil {
			t.Series = make([]int64, steps)
		}
		t.Upload += in
		t.Download += out
		if i < steps {
			t.Series[i] += in + out
		}
		o.Servers[id] = t
		o.Total.Upload += in
		o.Total.Download += out
	}
	return o, rows.Err()
}
