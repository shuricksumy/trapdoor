package history

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/shuricksumy/trapdoor/internal/api"
	"github.com/shuricksumy/trapdoor/internal/store"
)

func staysText(t *testing.T, e *env, since time.Time, names ...string) string {
	t.Helper()
	var keys []store.ClientKey
	for _, n := range names {
		keys = append(keys, store.ClientKey{Server: "default", Name: n})
	}
	list, err := Stays(context.Background(), e.db, keys, since)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, x := range list {
		s := fmt.Sprintf("%s %s %dx %ds %d-%d", x.Client.Name, x.IP, x.Sessions, x.Seconds, x.First.Unix()-t0.Unix(), x.Last.Unix()-t0.Unix())
		if x.Online {
			s += " online"
		}
		out = append(out, s)
	}
	return strings.Join(out, "; ")
}

func TestStaysFollowMoves(t *testing.T) {
	e := newEnv(t, t0)
	at := func(sec int, addr string) {
		s := sess(1, "phone", t0, 0, 0)
		s.RealAddress = addr
		e.src.sessions = []api.Session{s}
		e.poll(t0.Add(time.Duration(sec) * time.Second))
	}
	at(0, "203.0.113.7:4000")
	at(30, "203.0.113.7:5000") // another port is no move
	at(60, "198.51.100.9:4000")
	at(90, "198.51.100.9:4000")
	at(120, "203.0.113.7:4000") // back
	at(150, "203.0.113.7:4000")
	want := "phone 203.0.113.7 1x 90s 0-150 online; phone 198.51.100.9 1x 60s 60-120"
	if got := staysText(t, e, time.Time{}, "phone"); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	// Only the part since then counts.
	if got := staysText(t, e, t0.Add(130*time.Second), "phone"); got != "phone 203.0.113.7 1x 20s 130-150 online" {
		t.Errorf("since: %s", got)
	}

	// A web part that starts again goes on with the same session.
	e.col = &Collector{DB: e.db, Source: e.src, Agent: "default", Interval: 30 * time.Second, Log: e.col.Log, Now: e.col.Now}
	at(180, "192.0.2.1:1")
	e.src.sessions = nil
	e.poll(t0.Add(210 * time.Second))
	got := staysText(t, e, time.Time{}, "phone", "nobody")
	if !strings.Contains(got, "192.0.2.1 1x") || !strings.Contains(got, "203.0.113.7 1x 120s 0-180;") || strings.Contains(got, "online") {
		t.Errorf("after a restart: %s", got)
	}

	// Moves go with their session.
	if _, err := e.db.Exec(`DELETE FROM sessions`); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := e.db.QueryRow(`SELECT COUNT(*) FROM session_moves`).Scan(&n); err != nil || n != 0 {
		t.Errorf("%d moves left, %v", n, err)
	}
}
