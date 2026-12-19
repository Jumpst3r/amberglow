package circuitbreaker

import (
	"testing"
	"time"
)

// withClock swaps in a controllable clock for deterministic tests.
func withClock(b *Breaker, t *time.Time) {
	b.now = func() time.Time { return *t }
}

func TestClosedAllowsUntilThreshold(t *testing.T) {
	b := New(3, time.Minute)
	for i := 0; i < 5; i++ {
		if !b.Allow() {
			t.Fatalf("closed breaker must allow (iteration %d)", i)
		}
	}
	// Two failures stay under the threshold of three.
	b.Failure()
	b.Failure()
	if !b.Allow() {
		t.Fatal("breaker tripped before reaching threshold")
	}
	// Third consecutive failure trips it open.
	b.Failure()
	if b.Allow() {
		t.Fatal("breaker should be open after threshold failures")
	}
}

func TestSuccessResetsFailureCount(t *testing.T) {
	b := New(3, time.Minute)
	b.Failure()
	b.Failure()
	b.Success() // resets the streak
	b.Failure()
	b.Failure()
	if !b.Allow() {
		t.Fatal("success should have reset the failure count, keeping breaker closed")
	}
}

func TestOpenRejectsDuringCooldownThenProbes(t *testing.T) {
	now := time.Unix(0, 0)
	b := New(1, 30*time.Second)
	withClock(b, &now)

	b.Failure() // threshold of 1 → opens immediately
	if b.Allow() {
		t.Fatal("breaker should be open right after tripping")
	}

	// Still within the cooldown window.
	now = now.Add(29 * time.Second)
	if b.Allow() {
		t.Fatal("breaker should stay open during cooldown")
	}

	// Cooldown elapsed: exactly one probe is allowed (half-open).
	now = now.Add(2 * time.Second)
	if !b.Allow() {
		t.Fatal("breaker should permit a trial call after cooldown")
	}
	if b.Allow() {
		t.Fatal("breaker should reject concurrent calls while a probe is in flight")
	}
}

func TestHalfOpenProbeSuccessCloses(t *testing.T) {
	now := time.Unix(0, 0)
	b := New(1, 10*time.Second)
	withClock(b, &now)

	b.Failure()
	now = now.Add(11 * time.Second)
	if !b.Allow() {
		t.Fatal("expected probe to be allowed")
	}
	b.Success() // probe succeeded → closed
	if !b.Allow() {
		t.Fatal("breaker should be closed after a successful probe")
	}
}

func TestHalfOpenProbeFailureReopens(t *testing.T) {
	now := time.Unix(0, 0)
	b := New(1, 10*time.Second)
	withClock(b, &now)

	b.Failure()
	now = now.Add(11 * time.Second)
	if !b.Allow() {
		t.Fatal("expected probe to be allowed")
	}
	b.Failure() // probe failed → re-open for another cooldown
	if b.Allow() {
		t.Fatal("breaker should re-open after a failed probe")
	}
	now = now.Add(11 * time.Second)
	if !b.Allow() {
		t.Fatal("breaker should allow another probe after the second cooldown")
	}
}

func TestThresholdFloor(t *testing.T) {
	b := New(0, time.Second) // coerced to 1
	b.Failure()
	if b.Allow() {
		t.Fatal("threshold below 1 should behave as 1 and open after one failure")
	}
}

// A trial call that never reports back (its caller gave up on a cancelled
// context) must not leave the breaker refusing every call for good.
func TestUnreportedProbeIsReplacedAfterACooldown(t *testing.T) {
	now := time.Unix(0, 0)
	b := New(1, 30*time.Second)
	withClock(b, &now)

	b.Failure()
	now = now.Add(30 * time.Second)
	if !b.Allow() {
		t.Fatal("no trial call after the cooldown")
	}
	// The probe never calls Success or Failure.
	now = now.Add(29 * time.Second)
	if b.Allow() {
		t.Fatal("a second trial call while the first may still report")
	}
	now = now.Add(time.Second)
	if !b.Allow() {
		t.Fatal("breaker stuck half-open after its probe went silent")
	}
	b.Success()
	if !b.Allow() {
		t.Fatal("breaker not closed after the new probe succeeded")
	}
}
