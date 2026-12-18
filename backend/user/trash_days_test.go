package user

import (
	"testing"
	"time"
)

func TestTrashDaysRemainingRoundsUp(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	retention := 30 * 24 * time.Hour
	cases := []struct {
		name     string
		purgesAt time.Time
		want     int
	}{
		{"just deleted", now.Add(retention - time.Minute), 30},
		{"exactly 30 days", now.Add(retention), 30},
		{"a day and a bit", now.Add(25 * time.Hour), 2},
		{"an hour", now.Add(time.Hour), 1},
		{"due", now, 0},
		{"overdue", now.Add(-time.Hour), 0},
	}
	for _, c := range cases {
		if got := trashDaysRemaining(c.purgesAt, now); got != c.want {
			t.Errorf("%s: got %d, want %d", c.name, got, c.want)
		}
	}
}
