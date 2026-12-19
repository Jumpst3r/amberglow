// Package circuitbreaker provides a minimal, thread-safe circuit breaker that
// shields a flaky upstream from being hammered while it is returning errors.
//
// It implements the classic three-state model:
//
//   - Closed: the normal state. Every call is allowed. Consecutive failures are
//     counted; once they reach the threshold the breaker trips Open.
//   - Open: the upstream is considered unhealthy. Allow reports false for the
//     cooldown window, so callers fail fast without touching the network.
//   - Half-open: once the cooldown elapses, a single trial call is permitted
//     (further calls are rejected until it reports back, or for a cooldown if
//     it never does). Its success closes the breaker; its failure re-opens it
//     for another cooldown.
//
// Each upstream client owns its own Breaker, shared across all goroutines that
// use that client's DefaultClient.
package circuitbreaker

import (
	"log/slog"
	"sync"
	"time"
)

type state int

const (
	closed state = iota
	open
	halfOpen
)

// Breaker is a thread-safe circuit breaker. The zero value is not usable; call
// New.
type Breaker struct {
	mu        sync.Mutex
	state     state
	threshold int
	cooldown  time.Duration
	failures  int
	openUntil time.Time
	name      string
	trips     int
	lastTrip  time.Time
	// probeAt is when the half-open trial call was let through.
	probeAt time.Time

	// now is the clock, overridable in tests.
	now func() time.Time
}

// New returns a Breaker that trips Open after threshold consecutive failures and
// stays open for cooldown before allowing a trial call. A threshold below 1 is
// treated as 1.
func New(threshold int, cooldown time.Duration) *Breaker {
	if threshold < 1 {
		threshold = 1
	}
	return &Breaker{
		state:     closed,
		threshold: threshold,
		cooldown:  cooldown,
		now:       time.Now,
	}
}

// Allow reports whether a call may proceed. When the breaker is open it returns
// false until the cooldown elapses, after which it permits a single trial call
// (rejecting concurrent ones) until that call reports its outcome via Success or
// Failure.
func (b *Breaker) Allow() bool {
	b.mu.Lock()
	defer b.mu.Unlock()

	switch b.state {
	case open:
		if b.now().Before(b.openUntil) {
			return false
		}
		// Cooldown elapsed: promote to half-open and let this single caller probe.
		b.state = halfOpen
		b.probeAt = b.now()
		return true
	case halfOpen:
		// A probe is already in flight; make others wait for its result. A
		// probe that has not reported within a cooldown never will (its
		// caller returned on a cancelled context or some other early exit),
		// and without this the breaker would refuse every call for good.
		if b.now().Sub(b.probeAt) < b.cooldown {
			return false
		}
		b.probeAt = b.now()
		return true
	default: // closed
		return true
	}
}

// Success records a successful call, closing the breaker and clearing the
// failure count.
func (b *Breaker) Success() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.state != closed {
		// Only reached from half-open: the trial call got through.
		slog.Info("circuit breaker closed",
			slog.String("event", "circuitbreaker.closed"),
			slog.String("component", "circuitbreaker"),
			slog.String("breaker", b.label()),
			slog.Duration("open_for", b.now().Sub(b.lastTrip)),
		)
	}
	b.failures = 0
	b.state = closed
	b.openUntil = time.Time{}
}

// Failure records a failed call. A failure while half-open re-opens the breaker
// immediately; otherwise it increments the consecutive-failure count and trips
// the breaker open once the threshold is reached.
func (b *Breaker) Failure() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.state == halfOpen {
		b.trip()
		return
	}
	b.failures++
	if b.failures >= b.threshold {
		b.trip()
	}
}

// trip opens the breaker for a fresh cooldown. Callers must hold b.mu.
func (b *Breaker) trip() {
	// An upstream outage otherwise only shows up as degraded results: requests
	// short-circuit without an error worth logging. One record per trip.
	slog.Warn("circuit breaker opened",
		slog.String("event", "circuitbreaker.opened"),
		slog.String("component", "circuitbreaker"),
		slog.String("breaker", b.label()),
		slog.Bool("from_half_open", b.state == halfOpen),
		slog.Int("consecutive_failures", b.failures),
		slog.Duration("cooldown", b.cooldown),
	)
	b.state = open
	b.openUntil = b.now().Add(b.cooldown)
	b.trips++
	b.lastTrip = b.now()
}

var (
	registryMu sync.Mutex
	registry   []*Breaker
)

// NewNamed is New, registered under name so Snapshot reports its state and
// how often it has tripped in this process.
func NewNamed(name string, threshold int, cooldown time.Duration) *Breaker {
	b := New(threshold, cooldown)
	b.name = name
	registryMu.Lock()
	registry = append(registry, b)
	registryMu.Unlock()
	return b
}

// Status is a breaker's state as reported by Snapshot. Counts are since this
// process started.
type Status struct {
	Name      string     `json:"name"`
	State     string     `json:"state"`
	Trips     int        `json:"trips"`
	LastTrip  *time.Time `json:"last_trip,omitempty"`
	OpenUntil *time.Time `json:"open_until,omitempty"`
}

// Snapshot reports every named breaker.
func Snapshot() []Status {
	registryMu.Lock()
	bs := append([]*Breaker(nil), registry...)
	registryMu.Unlock()
	out := make([]Status, 0, len(bs))
	for _, b := range bs {
		b.mu.Lock()
		st := Status{Name: b.name, Trips: b.trips, State: [...]string{"closed", "open", "half-open"}[b.state]}
		if !b.lastTrip.IsZero() {
			t := b.lastTrip
			st.LastTrip = &t
		}
		if b.state == open && b.now().Before(b.openUntil) {
			t := b.openUntil
			st.OpenUntil = &t
		}
		b.mu.Unlock()
		out = append(out, st)
	}
	return out
}

func (b *Breaker) label() string {
	if b.name == "" {
		return "unnamed"
	}
	return b.name
}
