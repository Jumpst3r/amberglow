package user

import (
	"testing"
	"time"
)

func TestServerTiming(t *testing.T) {
	got := serverTiming(
		timing{"list", 12300 * time.Microsecond},
		timing{"tags", 4 * time.Millisecond},
	)
	if want := "list;dur=12.3, tags;dur=4.0"; got != want {
		t.Errorf("serverTiming = %q, want %q", got, want)
	}
	if got := serverTiming(); got != "" {
		t.Errorf("no parts: got %q, want empty", got)
	}
}
