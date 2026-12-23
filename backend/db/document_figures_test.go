package db

import (
	"errors"
	"testing"

	"github.com/google/uuid"
)

func addDocForFigures(t *testing.T, id, user, blob string) {
	t.Helper()
	if _, err := DB.Exec(`INSERT INTO documents (id, file_name, description, authors, user_id, user_name, pdf_blob_name)
		VALUES ($1, 'a.pdf', 'A paper', '', $2, 'Test', $3)`, id, user, blob); err != nil {
		t.Fatal(err)
	}
}

func TestDocumentFigures(t *testing.T) {
	requireTestDB(t)
	const user = "document-figures-user"
	const id, other = "bbbbbbbb-0000-0000-0000-0000000000f1", "bbbbbbbb-0000-0000-0000-0000000000f2"
	t.Cleanup(func() { _, _ = DB.Exec(`DELETE FROM documents WHERE user_id = $1`, user) })
	addDocForFigures(t, id, user, "one.pdf")
	addDocForFigures(t, other, user, "two.pdf")

	fig := DocumentFigure{DocumentID: id, Key: "figure-1", Kind: "figure", Label: "Figure 1", Caption: "Figure 1: A", Page: 2,
		Mentions: []string{"See Figure 1."}, Width: 10, Height: 20, ContentType: "image/png"}
	table := fig
	table.Key, table.Kind, table.Label, table.Body = "table-1", "table", "Table 1", "a  b\n1  2"

	if err := EnqueueDocumentFigures(id, "one.pdf", 1); err != nil {
		t.Fatal(err)
	}
	job, err := ClaimFigureJob("w1")
	if err != nil || job == nil || job.DocumentID != id || job.PDFBlob != "one.pdf" {
		t.Fatalf("ClaimFigureJob = %+v, %v", job, err)
	}
	if stale, err := FinishFigureJob(id, "w1", []DocumentFigure{fig, table}); err != nil || len(stale) != 0 {
		t.Fatalf("FinishFigureJob = %v, %v", stale, err)
	}
	figs, err := ListDocumentFigures([]string{id, other})
	if err != nil || len(figs) != 2 {
		t.Fatalf("ListDocumentFigures = %+v, %v", figs, err)
	}
	if figs[0].Mentions[0] != "See Figure 1." || figs[1].Body != table.Body || figs[1].ContentType != "image/png" {
		t.Errorf("figures did not come back as stored: %+v", figs)
	}
	if got, err := GetDocumentFigure(id, "table-1"); err != nil || got == nil || got.Label != "Table 1" {
		t.Errorf("GetDocumentFigure = %+v, %v", got, err)
	}
	if got, err := GetDocumentFigure(id, "figure-9"); err != nil || got != nil {
		t.Errorf("an unknown figure = %+v, %v", got, err)
	}

	// A newer reader replaces what the older one found, and names what is gone.
	if err := EnqueueDocumentFigures(id, "one.pdf", 2); err != nil {
		t.Fatal(err)
	}
	if job, _ := ClaimFigureJob("w1"); job == nil || job.Version != 2 {
		t.Fatalf("a newer version was not queued: %+v", job)
	}
	stale, err := FinishFigureJob(id, "w1", []DocumentFigure{table})
	if err != nil || len(stale) != 1 || stale[0] != "figure-1" {
		t.Errorf("stale = %v, %v", stale, err)
	}

	// A paper deleted while it is read.
	if err := EnqueueDocumentFigures(other, "two.pdf", 1); err != nil {
		t.Fatal(err)
	}
	if job, _ := ClaimFigureJob("w1"); job == nil || job.DocumentID != other {
		t.Fatalf("claimed %+v", job)
	}
	if _, err := DB.Exec(`DELETE FROM documents WHERE id = $1`, other); err != nil {
		t.Fatal(err)
	}
	if _, err := FinishFigureJob(other, "w1", []DocumentFigure{{DocumentID: other, Key: "figure-1", Kind: "figure"}}); !errors.Is(err, ErrDocumentGone) {
		t.Errorf("finishing a deleted paper: %v, want ErrDocumentGone", err)
	}
	// The rows go with the paper.
	if _, err := DB.Exec(`DELETE FROM documents WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if figs, _ := ListDocumentFigures([]string{id}); len(figs) != 0 {
		t.Errorf("a deleted paper still has %d figures", len(figs))
	}
}

func TestFigureBackfillQueue(t *testing.T) {
	requireTestDB(t)
	const user = "figure-backfill-user"
	ids := []string{
		"bbbbbbbb-0000-0000-0000-0000000000e1", // to read
		"bbbbbbbb-0000-0000-0000-0000000000e2", // to read
		"bbbbbbbb-0000-0000-0000-0000000000e3", // in the trash
		"bbbbbbbb-0000-0000-0000-0000000000e4", // no PDF
		"bbbbbbbb-0000-0000-0000-0000000000e5", // read already
	}
	t.Cleanup(func() { _, _ = DB.Exec(`DELETE FROM documents WHERE user_id = $1`, user) })
	before, err := CountFigureBackfillEligible(1)
	if err != nil {
		t.Fatal(err)
	}
	if before != 0 {
		t.Skipf("%d papers of other tests are in the way", before)
	}
	for i, id := range ids {
		blob := id + ".pdf"
		if i == 3 {
			blob = ""
		}
		addDocForFigures(t, id, user, blob)
	}
	if _, err := DB.Exec(`UPDATE documents SET deleted_at = NOW() WHERE id = $1`, ids[2]); err != nil {
		t.Fatal(err)
	}
	if err := EnqueueDocumentFigures(ids[4], ids[4]+".pdf", 1); err != nil {
		t.Fatal(err)
	}
	if job, _ := ClaimFigureJob("w"); job == nil || job.DocumentID != ids[4] {
		t.Fatalf("claimed %+v", job)
	}
	if _, err := FinishFigureJob(ids[4], "w", nil); err != nil {
		t.Fatal(err)
	}

	if n, err := CountFigureBackfillEligible(1); err != nil || n != 2 {
		t.Fatalf("eligible = %d, %v; want 2", n, err)
	}
	run := uuid.NewString()
	if n, err := EnqueueFigureBackfill(run, 1); err != nil || n != 2 {
		t.Fatalf("queued %d, %v; want 2", n, err)
	}

	// A new upload goes ahead of the backfill.
	const upload = "bbbbbbbb-0000-0000-0000-0000000000e6"
	addDocForFigures(t, upload, user, "new.pdf")
	if err := EnqueueDocumentFigures(upload, "new.pdf", 1); err != nil {
		t.Fatal(err)
	}
	if job, _ := ClaimFigureJob("w"); job == nil || job.DocumentID != upload {
		t.Fatalf("claimed %+v before the new upload", job)
	}
	if _, err := FinishFigureJob(upload, "w", nil); err != nil {
		t.Fatal(err)
	}

	job, err := ClaimFigureJob("w")
	if err != nil || job == nil {
		t.Fatalf("claim: %+v, %v", job, err)
	}
	if _, err := FinishFigureJob(job.DocumentID, "w", []DocumentFigure{{DocumentID: job.DocumentID, Key: "figure-1", Kind: "figure", Label: "Figure 1"}}); err != nil {
		t.Fatal(err)
	}
	p, err := FigureBackfillProgressOf(run)
	if err != nil || p.Done != 1 || p.Pending != 1 || p.Figures != 1 {
		t.Errorf("progress = %+v, %v", p, err)
	}

	// Another process carries the run on, with what is done still counted.
	next := uuid.NewString()
	if n, err := AdoptFigureBackfill(run, next); err != nil || n != 1 {
		t.Errorf("adopted %d, %v; want 1 still queued", n, err)
	}
	if p, _ := FigureBackfillProgressOf(next); p.Done != 1 || p.Pending != 1 {
		t.Errorf("adopted progress = %+v", p)
	}

	// Stopped, the rest is left for the next run.
	if err := CancelFigureBackfill(next); err != nil {
		t.Fatal(err)
	}
	if job, _ := ClaimFigureJob("w"); job != nil {
		t.Errorf("a stopped run still hands out %+v", job)
	}
	if n, _ := CountFigureBackfillEligible(1); n != 1 {
		t.Errorf("eligible after stopping = %d, want 1", n)
	}

	// A worker that dies gives its claim back.
	if _, err := EnqueueFigureBackfill(uuid.NewString(), 1); err != nil {
		t.Fatal(err)
	}
	if job, _ := ClaimFigureJob("dead-figures"); job == nil {
		t.Fatal("nothing to claim")
	}
	if err := ReleaseFigureClaims("dead"); err != nil {
		t.Fatal(err)
	}
	if job, _ := ClaimFigureJob("w"); job == nil {
		t.Error("a released claim was not handed out again")
	}
}
