package admin

import (
	"fmt"
	"testing"
	"time"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/rag"
)

func waitForFigures(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

// A run queues the papers still to be read, reports the worker's progress,
// stops when asked, and is carried on by the next process when its own ends.
func TestBackfillFigures(t *testing.T) {
	requireTestDB(t)
	const user = "backfill-figures-user"
	clean := func() {
		_, _ = db.DB.Exec(`DELETE FROM documents WHERE user_id = $1`, user)
		_, _ = db.DB.Exec(`DELETE FROM admin_job_runs WHERE kind = $1`, backfillFiguresJob.kind)
	}
	clean()
	t.Cleanup(clean)
	if n, err := db.CountFigureBackfillEligible(rag.FiguresVersion); err != nil || n != 0 {
		t.Skipf("%d papers of other tests are in the way (%v)", n, err)
	}
	for i := 1; i <= 3; i++ {
		id := fmt.Sprintf("bbbbbbbb-0003-0000-0000-0000000000f%d", i)
		if _, err := db.DB.Exec(`INSERT INTO documents (id, file_name, description, authors, user_id, user_name, pdf_blob_name)
			VALUES ($1, 'a.pdf', 'A paper', '', $2, 'Test', $3)`, id, user, id+".pdf"); err != nil {
			t.Fatal(err)
		}
	}
	read := func(figs ...db.DocumentFigure) {
		t.Helper()
		job, err := db.ClaimFigureJob("w")
		if err != nil || job == nil {
			t.Fatalf("claim: %+v, %v", job, err)
		}
		for i := range figs {
			figs[i].DocumentID = job.DocumentID
		}
		if _, err := db.FinishFigureJob(job.DocumentID, "w", figs); err != nil {
			t.Fatal(err)
		}
	}
	counters := func() backfillFiguresCounters {
		st := backfillFiguresJob.snapshot()
		return st["counters"].(backfillFiguresCounters)
	}

	if total, err := startBackfillFigures("admin@example.org", ""); err != nil || total != 3 {
		t.Fatalf("started with %d, %v; want 3", total, err)
	}
	if _, err := startBackfillFigures("", ""); err != db.ErrAdminJobRunning {
		t.Errorf("a second start = %v, want ErrAdminJobRunning", err)
	}
	read(db.DocumentFigure{Key: "figure-1", Kind: "figure"}, db.DocumentFigure{Key: "table-1", Kind: "table"})
	waitForFigures(t, "the progress of one paper", func() bool {
		return counters() == backfillFiguresCounters{Total: 3, Processed: 1, Figures: 1, Tables: 1}
	})

	if ok, err := backfillFiguresJob.requestCancel(); err != nil || !ok {
		t.Fatalf("cancel = %v, %v", ok, err)
	}
	waitForFigures(t, "the run to stop", func() bool { return !backfillFiguresJob.running() })
	if n, _ := db.CountFigureBackfillEligible(rag.FiguresVersion); n != 2 {
		t.Errorf("%d papers left after stopping, want 2", n)
	}

	// The next run takes the rest, and its process dies.
	runID, err := db.StartAdminJobRun(backfillFiguresJob.kind, "manual", "admin@example.org", nil)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := db.EnqueueFigureBackfill(runID, rag.FiguresVersion); err != nil || n != 2 {
		t.Fatalf("queued %d, %v; want 2", n, err)
	}
	read()
	if _, err := db.DB.Exec(`UPDATE admin_job_runs SET heartbeat_at = NOW() - INTERVAL '10 minutes' WHERE id = $1`, runID); err != nil {
		t.Fatal(err)
	}
	resumeBackfillFigures()
	if !backfillFiguresJob.running() {
		t.Fatal("the interrupted run was not carried on")
	}
	read()
	waitForFigures(t, "the resumed run to finish", func() bool { return !backfillFiguresJob.running() })
	if got, want := counters(), (backfillFiguresCounters{Total: 2, Processed: 2, WithNone: 2}); got != want {
		t.Errorf("counters = %+v, want %+v", got, want)
	}
	last, err := db.LatestAdminJobRun(backfillFiguresJob.kind)
	if err != nil || last == nil || last.Status != "finished" {
		t.Errorf("last run = %+v, %v", last, err)
	}
	resumeBackfillFigures()
	if backfillFiguresJob.running() {
		t.Error("a finished run was started again")
	}
}
