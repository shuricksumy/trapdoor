package api

import (
	"testing"
	"time"
)

func TestCRLDue(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	day := 24 * time.Hour
	for _, c := range []struct {
		name       string
		this, next time.Duration // from now
		due        bool
	}{
		{"ten years, fresh", -day, 3650 * day, false},
		{"ten years, 20 days left", -3630 * day, 20 * day, false},
		{"ten years, 10 days left", -3640 * day, 10 * day, true},
		{"a week, fetched today", -day, 6 * day, false},
		{"a week, 2 days left", -5 * day, 2 * day, false},
		{"a week, 1 day left", -6 * day, day, true},
		{"expired", -8 * day, -day, true},
		{"no this update", 0, 5 * day, true}, // lifetime unknown: 14 days
	} {
		crl := CRLInfo{NextUpdate: now.Add(c.next)}
		if c.this != 0 {
			crl.ThisUpdate = now.Add(c.this)
		}
		if got := crl.Due(now); got != c.due {
			t.Errorf("%s: due = %v", c.name, got)
		}
	}
	if (CRLInfo{}).Due(now) {
		t.Error("no CRL is due")
	}
}
