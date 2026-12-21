package db

import (
	"testing"
	"time"
)

// Fixture jobs for the fair-claim test: three PDFs of one account queued
// before one PDF of another.
const (
	fairUserBulk = "fair-claim-bulk@example.com"
	fairUserLate = "fair-claim-late@example.com"
	fairBulk1    = "b0b0b0b2-0000-0000-0000-000000000001"
	fairBulk2    = "b0b0b0b2-0000-0000-0000-000000000002"
	fairBulk3    = "b0b0b0b2-0000-0000-0000-000000000003"
	fairLate     = "b0b0b0b2-0000-0000-0000-000000000004"
)

var fairFixtureIDs = []string{fairBulk1, fairBulk2, fairBulk3, fairLate}

func insertFairQueuedPDF(t *testing.T, id, userID string, enqueuedAgo time.Duration) {
	t.Helper()
	if _, err := DB.Exec(`
		INSERT INTO jobs (id, user_id, type, status, extra, started_at, updated_at)
		VALUES ($1, $2, 'pdf', 'running', '{}', NOW(), NOW())`, id, userID); err != nil {
		t.Fatalf("inserting fixture job %s: %v", id, err)
	}
	if err := EnqueuePDFWork(id, "uploads/"+id+".pdf", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := DB.Exec(`UPDATE pdf_work_queue SET enqueued_at = NOW() - $2::interval WHERE job_id = $1`,
		id, enqueuedAgo.String()); err != nil {
		t.Fatal(err)
	}
}

// One account's bulk upload must not keep another account's paper waiting
// until the whole bulk is through: the second account's paper is claimed as
// soon as the first account already has a PDF in progress.
func TestClaimPDFWorkBatchSharesPipelinesBetweenAccounts(t *testing.T) {
	requireTestDB(t)
	drop := func() {
		for _, id := range fairFixtureIDs {
			DB.Exec(`DELETE FROM jobs WHERE id = $1`, id) // cascades to pdf_work_queue
		}
	}
	drop()
	t.Cleanup(drop)

	// Far older than anything else in a shared test database, so these are
	// the heads of their accounts' queues and win every tie on age.
	const century = 100 * 365 * 24 * time.Hour
	insertFairQueuedPDF(t, fairBulk1, fairUserBulk, century+4*time.Hour)
	insertFairQueuedPDF(t, fairBulk2, fairUserBulk, century+3*time.Hour)
	insertFairQueuedPDF(t, fairBulk3, fairUserBulk, century+2*time.Hour)
	insertFairQueuedPDF(t, fairLate, fairUserLate, century+time.Hour)

	var userOf string
	if err := DB.QueryRow(`SELECT user_id FROM pdf_work_queue WHERE job_id = $1`, fairLate).Scan(&userOf); err != nil {
		t.Fatal(err)
	}
	if userOf != fairUserLate {
		t.Fatalf("queue row carries user %q, want the job's owner %q", userOf, fairUserLate)
	}

	mine := map[string]bool{}
	for _, id := range fairFixtureIDs {
		mine[id] = true
	}
	// Claims one PDF of this test's, handing back any other test's row the
	// claim happens to pick (the database may be shared).
	claimOne := func() string {
		t.Helper()
		for range 50 {
			items, err := ClaimPDFWorkBatch(1, "fair-claim-test")
			if err != nil {
				t.Fatal(err)
			}
			if len(items) == 0 {
				t.Fatal("nothing claimed")
			}
			if mine[items[0].JobID] {
				return items[0].JobID
			}
			if _, err := DB.Exec(`UPDATE pdf_work_queue SET claimed_at = NULL, claimed_by = '' WHERE job_id = $1`, items[0].JobID); err != nil {
				t.Fatal(err)
			}
		}
		t.Fatal("kept claiming other tests' rows")
		return ""
	}

	var order []string
	for range fairFixtureIDs {
		order = append(order, claimOne())
	}
	want := []string{fairBulk1, fairLate, fairBulk2, fairBulk3}
	for i := range want {
		if order[i] != want[i] {
			t.Fatalf("claim order %v, want %v", order, want)
		}
	}
}

// Several PDFs claimed in one batch are spread across accounts too.
func TestClaimPDFWorkBatchSpreadsABatch(t *testing.T) {
	requireTestDB(t)
	drop := func() {
		for _, id := range fairFixtureIDs {
			DB.Exec(`DELETE FROM jobs WHERE id = $1`, id)
		}
	}
	drop()
	t.Cleanup(drop)

	// Older than the other test's fixtures and anyone else's rows.
	const ages = 200 * 365 * 24 * time.Hour
	insertFairQueuedPDF(t, fairBulk1, fairUserBulk, ages+4*time.Hour)
	insertFairQueuedPDF(t, fairBulk2, fairUserBulk, ages+3*time.Hour)
	insertFairQueuedPDF(t, fairBulk3, fairUserBulk, ages+2*time.Hour)
	insertFairQueuedPDF(t, fairLate, fairUserLate, ages+time.Hour)

	items, err := ClaimPDFWorkBatch(2, "fair-claim-batch-test")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, it := range items {
		got[it.JobID] = true
	}
	if len(items) != 2 || !got[fairBulk1] || !got[fairLate] {
		t.Fatalf("claimed %+v, want %s and %s", items, fairBulk1, fairLate)
	}
}
