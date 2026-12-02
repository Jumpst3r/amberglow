package db

import (
	"testing"
	"time"
)

// Fixture jobs for the orphan sweep, in the db package's 0000 slot.
const (
	orphanStale     = "b0b0b0b0-0000-0000-0000-000000000001" // running, no row, quiet for an hour
	orphanFresh     = "b0b0b0b0-0000-0000-0000-000000000002" // running, no row, just created
	orphanQueued    = "b0b0b0b0-0000-0000-0000-000000000003" // running, waiting in the queue
	orphanDone      = "b0b0b0b0-0000-0000-0000-000000000004" // finished; its row was deleted
	orphanFailed    = "b0b0b0b0-0000-0000-0000-000000000005" // failed; its row was deleted
	orphanOtherType = "b0b0b0b0-0000-0000-0000-000000000006" // running, but not a PDF job
)

var orphanFixtureIDs = []string{orphanStale, orphanFresh, orphanQueued, orphanDone, orphanFailed, orphanOtherType}

func clearOrphanFixtures(t *testing.T) func() {
	t.Helper()
	drop := func() {
		for _, id := range orphanFixtureIDs {
			DB.Exec(`DELETE FROM jobs WHERE id = $1`, id) // cascades to pdf_work_queue
		}
	}
	drop()
	return drop
}

func insertOrphanFixtureJob(t *testing.T, id, jobType, status string, age time.Duration) {
	t.Helper()
	// One user per job keeps clear of the one-running-job-per-user index.
	if _, err := DB.Exec(`
		INSERT INTO jobs (id, user_id, type, status, extra, started_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, NOW() - $6::interval, NOW() - $6::interval)`,
		id, "orphan-sweep-"+id+"@example.com", jobType, status,
		`{"blob_name":"uploads/`+id+`.pdf","file_path":"/tmp/`+id+`.pdf"}`, age.String(),
	); err != nil {
		t.Fatalf("inserting fixture job %s: %v", id, err)
	}
}

func workQueueRow(t *testing.T, jobID string) (blobName, filePath string, ok bool) {
	t.Helper()
	err := DB.QueryRow(`SELECT blob_name, file_path FROM pdf_work_queue WHERE job_id = $1`, jobID).
		Scan(&blobName, &filePath)
	if err != nil {
		return "", "", false
	}
	return blobName, filePath, true
}

// The sweep must only revive a PDF job that is running, has no work-queue row
// and has gone quiet. Every other running job is either waiting in the queue
// or about to be, and a finished job has no business running again: re-queueing
// those is how a cold-starting worker used to run a just-finished import twice
// and fail the second run on documents_pkey.
func TestRequeueOrphanedPDFJobsRevivesOnlyStrandedJobs(t *testing.T) {
	requireTestDB(t)
	defer clearOrphanFixtures(t)()

	insertOrphanFixtureJob(t, orphanStale, "pdf", "running", time.Hour)
	insertOrphanFixtureJob(t, orphanFresh, "pdf", "running", 0)
	insertOrphanFixtureJob(t, orphanQueued, "pdf", "running", time.Hour)
	insertOrphanFixtureJob(t, orphanDone, "pdf", "done", time.Hour)
	insertOrphanFixtureJob(t, orphanFailed, "pdf", "failed", time.Hour)
	insertOrphanFixtureJob(t, orphanOtherType, "citation-count", "running", time.Hour)
	if err := EnqueuePDFWork(orphanQueued, "uploads/queued.pdf", ""); err != nil {
		t.Fatalf("EnqueuePDFWork: %v", err)
	}

	ids, err := RequeueOrphanedPDFJobs(10 * time.Minute)
	if err != nil {
		t.Fatalf("RequeueOrphanedPDFJobs: %v", err)
	}
	// Other tests share the database, so look only at this test's jobs.
	got := map[string]bool{}
	for _, id := range ids {
		got[id] = true
	}
	for _, id := range orphanFixtureIDs {
		if want := id == orphanStale; got[id] != want {
			t.Errorf("job %s requeued = %v, want %v", id, got[id], want)
		}
	}

	blobName, filePath, ok := workQueueRow(t, orphanStale)
	if !ok {
		t.Fatalf("the stranded job has no work-queue row after the sweep")
	}
	if blobName != "uploads/"+orphanStale+".pdf" || filePath != "/tmp/"+orphanStale+".pdf" {
		t.Errorf("requeued row = (%q, %q), want the job's own blob_name and file_path", blobName, filePath)
	}
	for _, id := range []string{orphanFresh, orphanDone, orphanFailed, orphanOtherType} {
		if _, _, ok := workQueueRow(t, id); ok {
			t.Errorf("job %s gained a work-queue row it should not have", id)
		}
	}
	if blobName, _, _ := workQueueRow(t, orphanQueued); blobName != "uploads/queued.pdf" {
		t.Errorf("the queued job's existing row was rewritten: blob_name = %q", blobName)
	}

	// Once requeued the job has its row, so a second sweep (another replica,
	// the next tick) leaves it alone.
	ids, err = RequeueOrphanedPDFJobs(10 * time.Minute)
	if err != nil {
		t.Fatalf("second RequeueOrphanedPDFJobs: %v", err)
	}
	for _, id := range ids {
		if id == orphanStale {
			t.Errorf("a second sweep requeued %s again", id)
		}
	}
}
