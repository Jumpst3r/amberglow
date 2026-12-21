package refimport

import (
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/jobs"
)

var workerTestInit sync.Once

func requireWorkerDB(t *testing.T) {
	t.Helper()
	dsn := os.Getenv("TEST_POSTGRES_URL")
	if dsn == "" {
		t.Skip("TEST_POSTGRES_URL not set; skipping database integration test")
	}
	workerTestInit.Do(func() {
		if db.DB == nil {
			if err := db.Connect(dsn); err != nil {
				t.Fatalf("connecting to the test database: %v", err)
			}
		}
		if jobs.R == nil {
			jobs.Init()
		}
	})
}

// claim takes this job's queue row, as the poll loop would.
func claim(t *testing.T, jobID string) db.RefImportQueueItem {
	t.Helper()
	items, err := db.ClaimRefImportBatch(10, "test-worker")
	if err != nil {
		t.Fatalf("claim: %v", err)
	}
	var mine *db.RefImportQueueItem
	for i := range items {
		if items[i].JobID == jobID {
			mine = &items[i]
		} else {
			_ = db.ReleaseRefImportClaim(items[i].JobID)
		}
	}
	if mine == nil {
		t.Fatalf("job %s was not claimable", jobID)
	}
	return *mine
}

// The entries that are new to the library are added while the owner reviews
// the duplicates, not after; and the tally tells the papers added without a
// PDF from those with one, leaving the skipped duplicate out of both.
func TestNewEntriesAreAddedWhileDuplicatesWaitForReview(t *testing.T) {
	requireWorkerDB(t)
	const owner = "refimport-review@example.com"
	t.Cleanup(func() { _, _ = db.DB.Exec(`DELETE FROM documents WHERE user_id = $1`, owner) })

	if _, err := db.DB.Exec(`
		INSERT INTO documents (id, file_name, description, authors, user_id, user_name, is_research_paper, doi)
		VALUES ($1, 'existing.pdf', 'A Generated Paper Already In The Library', 'Hopper, Grace', $2, 'Reader', TRUE, '10.5555/refimport.dup')`,
		uuid.NewString(), owner); err != nil {
		t.Fatalf("seeding document: %v", err)
	}

	bib := `@article{dup2020,
  title = {A Generated Paper Already In The Library},
  author = {Hopper, Grace},
  year = {2020},
  doi = {10.5555/refimport.dup}
}

@article{fresh2021,
  title = {Another Generated Paper That Is New},
  author = {Turing, Alan},
  year = {2021},
  doi = {10.5555/refimport.new}
}
`
	path := filepath.Join(t.TempDir(), "refs.bib")
	if err := os.WriteFile(path, []byte(bib), 0o600); err != nil {
		t.Fatal(err)
	}

	var added []string
	prev := addEntry
	addEntry = func(e RefEntry, _ string, _ bool, _, _, _, _ string, _ *db.StorageBudget) (string, pdfOutcome, error) {
		added = append(added, e.DOI)
		return "", pdfNone, nil
	}
	t.Cleanup(func() { addEntry = prev })

	job := jobs.R.StartMulti(JobType, owner, map[string]any{
		"file_name": "refs.bib", "ext": ".bib", "user_name": "Reader", "file_path": path, "stage": "queued",
	})
	if job == nil {
		t.Fatal("could not start the job")
	}
	if err := db.EnqueueRefImport(job.ID(), "", path, "", ""); err != nil {
		t.Fatalf("enqueue: %v", err)
	}

	processImport(claim(t, job.ID()))

	if len(added) != 1 || added[0] != "10.5555/refimport.new" {
		t.Fatalf("added before the review: %v, want only the new entry", added)
	}
	row, err := db.GetJobByID(job.ID())
	if err != nil || row == nil {
		t.Fatalf("job row: %v", err)
	}
	if stage, _ := row.Extra["stage"].(string); stage != "awaiting_review" {
		t.Fatalf("stage %q, want awaiting_review", stage)
	}
	if items, _ := db.ClaimRefImportBatch(10, "test-worker"); len(items) > 0 {
		for _, it := range items {
			_ = db.ReleaseRefImportClaim(it.JobID)
			if it.JobID == job.ID() {
				t.Fatal("the job was claimable while its review is open")
			}
		}
	}

	// The owner skips the duplicate.
	entries, err := db.ListRefImportEntriesByJob(job.ID())
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if len(e.Matches) > 0 {
			if err := db.SetRefImportEntryResolution(e.ID, "skip", nil); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := db.UnholdRefImport(job.ID()); err != nil {
		t.Fatal(err)
	}

	processImport(claim(t, job.ID()))

	if len(added) != 1 {
		t.Fatalf("added %v; the new entry must not be added twice", added)
	}
	row, err = db.GetJobByID(job.ID())
	if err != nil || row == nil {
		t.Fatalf("job row: %v", err)
	}
	if row.Status != "completed" {
		t.Fatalf("status %q, want completed", row.Status)
	}
	withPDF, refs, skipped := intFromExtra(row.Extra, "with_pdf"), intFromExtra(row.Extra, "references"), intFromExtra(row.Extra, "skipped")
	if withPDF != 0 || refs != 1 || skipped != 1 {
		t.Fatalf("tally with_pdf=%d references=%d skipped=%d, want 0, 1, 1", withPDF, refs, skipped)
	}
}
