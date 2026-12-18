package rag

import (
	"testing"

	"github.com/Jumpst3r/amberglow/backend/db"
)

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

// A reference-file import tells the papers it added with a PDF from those
// added as references, and leaves the duplicates it skipped out of both.
func TestBatchFromRowRefImportTally(t *testing.T) {
	row := db.JobRow{Type: "refimport", ProgressCurrent: 2, ProgressTotal: 2, Extra: map[string]any{
		"total_items": float64(2), "imported": float64(1), "skipped": float64(1),
		"replaced": float64(0), "merged": float64(0), "failed": float64(0),
		"with_pdf": float64(0), "fetched_pdf": float64(0), "references": float64(1),
	}}
	b := batchFromRow(row)
	if b.WithPDF != 0 || b.References != 1 || b.Duplicates != 1 {
		t.Fatalf("with_pdf=%d references=%d duplicates=%d, want 0, 1, 1", b.WithPDF, b.References, b.Duplicates)
	}

	row.Extra["with_pdf"], row.Extra["fetched_pdf"], row.Extra["references"] = float64(3), float64(2), float64(4)
	row.Extra["merged"] = float64(1)
	b = batchFromRow(row)
	if b.WithPDF != 3 || b.FetchedPDF != 2 || b.References != 4 || b.Merged != 1 {
		t.Fatalf("got %+v, want 3 with PDF (2 fetched), 4 references, 1 merged", b)
	}

	// An import recorded before the split still shows what it added.
	legacy := db.JobRow{Type: "refimport", Extra: map[string]any{
		"imported": float64(2), "replaced": float64(1), "merged": float64(1), "skipped": float64(1),
	}}
	b = batchFromRow(legacy)
	if b.WithPDF != 3 || b.References != 0 || b.Merged != 1 || b.Duplicates != 1 {
		t.Fatalf("legacy: got %+v", b)
	}
}
