package db

import (
	"testing"
	"time"
)

// Fixture jobs for the stalled-sweep and claim-order tests.
const (
	waitingPDF  = "b0b0b0b1-0000-0000-0000-000000000001" // queued, unclaimed row, quiet for an hour
	progressPDF = "b0b0b0b1-0000-0000-0000-000000000002" // another PDF job that just finished
	claimFirst  = "b0b0b0b1-0000-0000-0000-00000000000f" // enqueued earliest, highest id
	claimSecond = "b0b0b0b1-0000-0000-0000-00000000000a" // enqueued later, lowest id
)

func clearStalledQueueFixtures(t *testing.T) {
	t.Helper()
	drop := func() {
		for _, id := range []string{waitingPDF, progressPDF, claimFirst, claimSecond} {
			DB.Exec(`DELETE FROM jobs WHERE id = $1`, id) // cascades to pdf_work_queue
		}
	}
	drop()
	t.Cleanup(drop)
}

func insertQueuedPDF(t *testing.T, id string, enqueuedAgo time.Duration) {
	t.Helper()
	insertOrphanFixtureJob(t, id, "pdf", "running", time.Hour)
	if _, err := DB.Exec(`UPDATE jobs SET extra = extra || '{"stage":"queued"}' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if err := EnqueuePDFWork(id, "uploads/"+id+".pdf", "/tmp/"+id+".pdf"); err != nil {
		t.Fatal(err)
	}
	if _, err := DB.Exec(`UPDATE pdf_work_queue SET enqueued_at = NOW() - $2::interval WHERE job_id = $1`, id, enqueuedAgo.String()); err != nil {
		t.Fatal(err)
	}
}

func stalledIDs(t *testing.T, window time.Duration) map[string]bool {
	t.Helper()
	stalled, err := FailStalledJobs(window)
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for _, j := range stalled {
		ids[j.ID] = true
	}
	return ids
}

// A PDF waiting its turn behind a large import is not timed out while other
// PDF jobs are finishing, but is once the queue has stopped moving.
func TestFailStalledJobsSparesQueuedPDFsWhileTheQueueMoves(t *testing.T) {
	requireTestDB(t)
	clearStalledQueueFixtures(t)

	insertQueuedPDF(t, waitingPDF, time.Hour)
	insertOrphanFixtureJob(t, progressPDF, "pdf", "done", 0)

	if stalledIDs(t, 20*time.Minute)[waitingPDF] {
		t.Fatal("queued PDF timed out while another PDF job had just finished")
	}

	if _, err := DB.Exec(`UPDATE jobs SET updated_at = NOW() - interval '1 hour' WHERE id = $1`, progressPDF); err != nil {
		t.Fatal(err)
	}
	if !stalledIDs(t, 20*time.Minute)[waitingPDF] {
		t.Fatal("queued PDF not timed out although no PDF job had progressed for the whole window")
	}
}

// The work queue hands out the oldest PDF first, not the lowest job id.
func TestClaimPDFWorkBatchTakesOldestFirst(t *testing.T) {
	requireTestDB(t)
	clearStalledQueueFixtures(t)

	insertQueuedPDF(t, claimFirst, 100*365*24*time.Hour)
	insertQueuedPDF(t, claimSecond, 99*365*24*time.Hour)

	items, err := ClaimPDFWorkBatch(1, "claim-order-test")
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].JobID != claimFirst {
		t.Fatalf("claimed %+v, want %s (enqueued first)", items, claimFirst)
	}
}
