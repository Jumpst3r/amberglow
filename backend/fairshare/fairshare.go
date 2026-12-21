// Package fairshare shares a scarce resource between accounts.
//
// A Gate admits a fixed number of holders at once. While some wait, a freed
// slot goes to the waiting account with the fewest slots already held, ties
// going round-robin in the order the accounts started waiting; within one
// account, callers are served first come, first served. One account with a
// thousand requests in flight therefore delays another account's single
// request by about one turn, not by a thousand.
package fairshare

import (
	"context"
	"sync"
)

// Gate admits up to n holders at once, shared fairly between keys (accounts).
// The zero value is not usable; call NewGate.
type Gate struct {
	mu     sync.Mutex
	free   int
	held   map[string]int
	queues map[string][]*waiter
	// ring holds the keys with waiters, in the order they get their turn.
	ring    []string
	waiting int
}

type waiter struct {
	ready   chan struct{}
	granted bool
}

// NewGate returns a gate of n slots (at least 1).
func NewGate(n int) *Gate {
	if n < 1 {
		n = 1
	}
	return &Gate{free: n, held: map[string]int{}, queues: map[string][]*waiter{}}
}

// Acquire waits for a slot on behalf of key and returns the function that
// gives it back; call it exactly once (further calls do nothing). It returns
// ctx's error, holding nothing, if ctx ends first.
func (g *Gate) Acquire(ctx context.Context, key string) (release func(), err error) {
	g.mu.Lock()
	if g.free > 0 && g.waiting == 0 {
		g.free--
		g.held[key]++
		g.mu.Unlock()
		return g.releaser(key), nil
	}
	w := &waiter{ready: make(chan struct{})}
	if len(g.queues[key]) == 0 {
		g.ring = append(g.ring, key)
	}
	g.queues[key] = append(g.queues[key], w)
	g.waiting++
	g.mu.Unlock()

	select {
	case <-w.ready:
		return g.releaser(key), nil
	case <-ctx.Done():
	}
	g.mu.Lock()
	if w.granted {
		// Handed a slot just as ctx ended: give it straight back.
		g.mu.Unlock()
		g.releaser(key)()
		return nil, ctx.Err()
	}
	q := g.queues[key]
	for i, x := range q {
		if x == w {
			q = append(q[:i], q[i+1:]...)
			break
		}
	}
	if len(q) == 0 {
		delete(g.queues, key)
		g.dropFromRing(key)
	} else {
		g.queues[key] = q
	}
	g.waiting--
	g.mu.Unlock()
	return nil, ctx.Err()
}

// Waiting reports how many callers are waiting for a slot.
func (g *Gate) Waiting() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.waiting
}

func (g *Gate) releaser(key string) func() {
	var once sync.Once
	return func() { once.Do(func() { g.release(key) }) }
}

func (g *Gate) release(key string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.held[key]--; g.held[key] <= 0 {
		delete(g.held, key)
	}
	if len(g.ring) == 0 {
		g.free++
		return
	}
	// The waiting key holding the fewest slots; the earliest in the ring
	// among equals.
	best := 0
	for i := 1; i < len(g.ring); i++ {
		if g.held[g.ring[i]] < g.held[g.ring[best]] {
			best = i
		}
	}
	next := g.ring[best]
	g.ring = append(g.ring[:best], g.ring[best+1:]...)
	q := g.queues[next]
	w := q[0]
	if len(q) > 1 {
		g.queues[next] = q[1:]
		g.ring = append(g.ring, next)
	} else {
		delete(g.queues, next)
	}
	g.waiting--
	g.held[next]++
	w.granted = true
	close(w.ready)
}

func (g *Gate) dropFromRing(key string) {
	for i, k := range g.ring {
		if k == key {
			g.ring = append(g.ring[:i], g.ring[i+1:]...)
			return
		}
	}
}
