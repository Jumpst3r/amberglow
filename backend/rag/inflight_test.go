package rag

import (
	"testing"
	"time"
)

func TestInflightDrainWaitsForOpenSpans(t *testing.T) {
	var tr inflightTracker
	if !tr.begin() {
		t.Fatal("begin before drain should succeed")
	}
	go func() {
		time.Sleep(20 * time.Millisecond)
		tr.end()
	}()
	if open := tr.drain(time.Second); open != 0 {
		t.Fatalf("drain returned %d open spans, want 0", open)
	}
	if tr.begin() {
		t.Fatal("begin after drain should refuse")
	}
}

func TestInflightDrainTimesOut(t *testing.T) {
	var tr inflightTracker
	tr.begin()
	tr.begin()
	start := time.Now()
	if open := tr.drain(30 * time.Millisecond); open != 2 {
		t.Fatalf("drain returned %d open spans, want 2", open)
	}
	if time.Since(start) > time.Second {
		t.Fatal("drain did not honour its timeout")
	}
	// Spans ending after a timed-out drain must not panic.
	tr.end()
	tr.end()
}

func TestInflightDrainIdle(t *testing.T) {
	var tr inflightTracker
	if open := tr.drain(time.Hour); open != 0 {
		t.Fatalf("idle drain returned %d, want 0", open)
	}
}
