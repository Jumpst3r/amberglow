package jobs

import (
	"testing"

	"github.com/Jumpst3r/amberglow/backend/db"
)

// A running PDF job found at worker startup is usually one the API tier just
// queued, not one this replica dropped. Failing or re-queueing it from here is
// what ran finished imports twice; the work queue recovers the real orphans.
func TestRecoverInterruptedLeavesPDFJobsToTheWorkQueue(t *testing.T) {
	queued := fromRow(db.JobRow{ID: "queued", Type: "pdf", Status: "running", Extra: map[string]any{"stage": "queued"}})
	finished := fromRow(db.JobRow{ID: "finished", Type: "pdf", Status: "done", Extra: map[string]any{"stage": "done"}})
	r := &Registry{jobs: map[string]*Job{queued.id: queued, finished.id: finished}}

	r.RecoverInterrupted()

	if s := queued.Snapshot(); s.Status != "running" || s.Extra["stage"] != "queued" {
		t.Errorf("queued PDF job became %q at stage %v, want it untouched", s.Status, s.Extra["stage"])
	}
	if s := finished.Snapshot(); s.Status != "done" {
		t.Errorf("finished PDF job became %q, want done", s.Status)
	}
}

func TestIsTerminalStatus(t *testing.T) {
	for status, want := range map[string]bool{
		"done": true, "completed": true, "failed": true, "error": true,
		"running": false, "paused": false, "": false,
	} {
		if got := IsTerminalStatus(status); got != want {
			t.Errorf("IsTerminalStatus(%q) = %v, want %v", status, got, want)
		}
	}
}
