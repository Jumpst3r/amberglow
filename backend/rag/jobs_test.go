package rag

import "testing"

// A work-queue row can outlive its job's run (a duplicate enqueue, a reclaim
// racing completion). Processing it again re-inserts a document that already
// exists and overwrites the finished job with that failure, so the worker
// drops rows whose job is already final.
func TestClaimedJobRunnable(t *testing.T) {
	for status, want := range map[string]bool{
		"running": true,
		"paused":  true,
		"done":    false,
		"failed":  false,
	} {
		if got := claimedJobRunnable(status); got != want {
			t.Errorf("claimedJobRunnable(%q) = %v, want %v", status, got, want)
		}
	}
}
