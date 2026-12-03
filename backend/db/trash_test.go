package db

import (
	"testing"
	"time"
)

func TestTrashRetention(t *testing.T) {
	tests := []struct {
		name string
		env  string
		want time.Duration
	}{
		{"unset falls back to the default", "", DefaultTrashRetentionDays * 24 * time.Hour},
		{"a plain number of days", "7", 7 * 24 * time.Hour},
		// Zero is a real choice: an operator who wants deletion to stay
		// effectively immediate keeps the undo toast and loses the shelf.
		{"zero purges on the next tick", "0", 0},
		// A misconfigured variable must not turn into instant destruction or
		// into a trash that is never emptied.
		{"nonsense falls back", "thirty", DefaultTrashRetentionDays * 24 * time.Hour},
		{"negative falls back", "-5", DefaultTrashRetentionDays * 24 * time.Hour},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("TRASH_RETENTION_DAYS", tc.env)
			if got := TrashRetention(); got != tc.want {
				t.Errorf("TrashRetention() = %v, want %v", got, tc.want)
			}
		})
	}
}

// The retention window reaches Postgres as an interval literal, so it has to
// survive the round trip exactly — a day-granular literal would round a short
// window set for a test down to nothing.
func TestIntervalString(t *testing.T) {
	tests := []struct {
		in   time.Duration
		want string
	}{
		{30 * 24 * time.Hour, "2592000 seconds"},
		{90 * time.Minute, "5400 seconds"},
		{0, "0 seconds"},
		{-time.Hour, "0 seconds"},
	}
	for _, tc := range tests {
		if got := intervalString(tc.in); got != tc.want {
			t.Errorf("intervalString(%v) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
