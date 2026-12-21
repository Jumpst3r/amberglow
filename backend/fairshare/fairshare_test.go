package fairshare

import (
	"context"
	"errors"
	"testing"
	"time"
)

// queue starts a waiter for key that sends its name and its release to out
// once it holds a slot. It returns once the waiter is queued, so waiters are
// queued in call order.
func queue(t *testing.T, g *Gate, out chan<- grant, key, name string) {
	t.Helper()
	before := g.Waiting()
	go func() {
		rel, err := g.Acquire(context.Background(), key)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			return
		}
		out <- grant{name, rel}
	}()
	deadline := time.Now().Add(2 * time.Second)
	for g.Waiting() == before {
		if time.Now().After(deadline) {
			t.Fatalf("%s never queued", name)
		}
		time.Sleep(time.Millisecond)
	}
}

type grant struct {
	name    string
	release func()
}

func next(t *testing.T, granted <-chan grant) grant {
	t.Helper()
	select {
	case gr := <-granted:
		return gr
	case <-time.After(2 * time.Second):
		t.Fatal("no waiter was granted a slot")
		return grant{}
	}
}

// An account that queued three requests before another account queued one
// is served one at a time, alternating, rather than all three first.
func TestGateTakesAccountsInTurn(t *testing.T) {
	g := NewGate(1)
	holder, err := g.Acquire(context.Background(), "other")
	if err != nil {
		t.Fatal(err)
	}
	granted := make(chan grant, 4)
	queue(t, g, granted, "a", "a1")
	queue(t, g, granted, "a", "a2")
	queue(t, g, granted, "a", "a3")
	queue(t, g, granted, "b", "b1")

	holder()
	var order []string
	for range 4 {
		gr := next(t, granted)
		order = append(order, gr.name)
		gr.release()
	}
	want := []string{"a1", "b1", "a2", "a3"}
	for i := range want {
		if order[i] != want[i] {
			t.Fatalf("served %v, want %v", order, want)
		}
	}
}

// A freed slot goes to the waiting account holding the fewest slots, even if
// another account has waited longer.
func TestGatePrefersTheAccountHoldingLess(t *testing.T) {
	g := NewGate(2)
	r1, _ := g.Acquire(context.Background(), "a")
	r2, _ := g.Acquire(context.Background(), "a")
	granted := make(chan grant, 2)
	queue(t, g, granted, "a", "a3")
	queue(t, g, granted, "b", "b1")

	r1()
	if gr := next(t, granted); gr.name != "b1" {
		t.Fatalf("slot went to %s, want b1 (a already holds one)", gr.name)
	} else {
		defer gr.release()
	}
	r2()
	if gr := next(t, granted); gr.name != "a3" {
		t.Fatalf("slot went to %s, want a3", gr.name)
	} else {
		gr.release()
	}
}

// A waiter whose context ends leaves the queue holding nothing, and the slot
// goes to the next one.
func TestGateDropsCancelledWaiters(t *testing.T) {
	g := NewGate(1)
	holder, _ := g.Acquire(context.Background(), "a")

	ctx, cancel := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	go func() {
		_, err := g.Acquire(ctx, "b")
		errc <- err
	}()
	for g.Waiting() == 0 {
		time.Sleep(time.Millisecond)
	}
	granted := make(chan grant, 1)
	queue(t, g, granted, "c", "c1")
	cancel()
	if err := <-errc; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled waiter returned %v", err)
	}
	if n := g.Waiting(); n != 1 {
		t.Fatalf("%d waiting after the cancellation, want 1", n)
	}
	holder()
	holder() // a second call is a no-op
	if gr := next(t, granted); gr.name != "c1" {
		t.Fatalf("slot went to %s, want c1", gr.name)
	} else {
		gr.release()
	}

	// The slot is free again.
	r, err := g.Acquire(context.Background(), "d")
	if err != nil {
		t.Fatal(err)
	}
	r()
}

func TestGateWithFreeSlotsDoesNotWait(t *testing.T) {
	g := NewGate(2)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	r1, err1 := g.Acquire(ctx, "a")
	r2, err2 := g.Acquire(ctx, "a")
	if err1 != nil || err2 != nil {
		t.Fatalf("acquires with free slots failed: %v, %v", err1, err2)
	}
	r1()
	r2()
}
