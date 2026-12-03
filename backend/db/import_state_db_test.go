package db

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

func listedIDs(t *testing.T, userID string) map[string]Document {
	t.Helper()
	docs, version, err := ListDocumentsWithVersion(userID)
	if err != nil {
		t.Fatal(err)
	}
	v, err := GetLibraryVersion(userID)
	if err != nil {
		t.Fatal(err)
	}
	if v.Count != version.Count {
		t.Fatalf("library fingerprint counts %d, list returned %d", v.Count, version.Count)
	}
	out := map[string]Document{}
	for _, d := range docs {
		out[d.ID] = d
	}
	return out
}

func TestImportStateHidesRowsUntilWhole(t *testing.T) {
	requireTestDB(t)
	userID := "import-state-" + uuid.NewString()
	t.Cleanup(func() { DB.Exec(`DELETE FROM documents WHERE user_id = $1`, userID) })

	doc := &Document{FileName: "a.bib", Description: "A Paper", UserID: userID, ImportedVia: "zotero", ImportState: ImportStateWriting}
	if err := InsertDocument(doc); err != nil {
		t.Fatal(err)
	}
	if _, ok := listedIDs(t, userID)[doc.ID]; ok {
		t.Fatal("a row still being written is listed")
	}

	if err := SetDocumentImportState(doc.ID, ImportStatePDFPending); err != nil {
		t.Fatal(err)
	}
	got, ok := listedIDs(t, userID)[doc.ID]
	if !ok || got.ImportState != ImportStatePDFPending {
		t.Fatalf("pending row: listed=%v state=%q", ok, got.ImportState)
	}

	// The attach settles it.
	attached, err := AttachDocumentPDF(doc.ID, "blob", "a.pdf", "hash-"+doc.ID, 3, 10, 100, IngestTimings{})
	if err != nil || !attached {
		t.Fatalf("attach: %v %v", attached, err)
	}
	if got := listedIDs(t, userID)[doc.ID]; got.ImportState != "" {
		t.Fatalf("state after attach = %q", got.ImportState)
	}
}

func TestClearPDFPendingOnlyTouchesPendingRows(t *testing.T) {
	requireTestDB(t)
	userID := "import-state-" + uuid.NewString()
	t.Cleanup(func() { DB.Exec(`DELETE FROM documents WHERE user_id = $1`, userID) })

	pending := &Document{FileName: "p.bib", Description: "P", UserID: userID, ImportState: ImportStatePDFPending}
	writing := &Document{FileName: "w.bib", Description: "W", UserID: userID, ImportState: ImportStateWriting}
	for _, d := range []*Document{pending, writing} {
		if err := InsertDocument(d); err != nil {
			t.Fatal(err)
		}
	}
	for _, d := range []*Document{pending, writing} {
		if err := ClearDocumentPDFPending(d.ID); err != nil {
			t.Fatal(err)
		}
	}
	var p, w string
	DB.QueryRow(`SELECT import_state FROM documents WHERE id = $1`, pending.ID).Scan(&p)
	DB.QueryRow(`SELECT import_state FROM documents WHERE id = $1`, writing.ID).Scan(&w)
	if p != "" || w != ImportStateWriting {
		t.Fatalf("pending -> %q, writing -> %q", p, w)
	}
}

func TestSweepSettlesAbandonedImports(t *testing.T) {
	requireTestDB(t)
	userID := "import-state-" + uuid.NewString()
	t.Cleanup(func() {
		DB.Exec(`DELETE FROM documents WHERE user_id = $1`, userID)
		DB.Exec(`DELETE FROM jobs WHERE user_id = $1`, userID)
	})

	insert := func(state string) string {
		d := &Document{FileName: "x.bib", Description: "X", UserID: userID, ImportState: state}
		if err := InsertDocument(d); err != nil {
			t.Fatal(err)
		}
		// Old enough for the sweep.
		DB.Exec(`UPDATE documents SET created_at = NOW() - interval '1 hour', updated_at = NOW() - interval '1 hour' WHERE id = $1`, d.ID)
		return d.ID
	}
	staleWriting := insert(ImportStateWriting)
	orphanPending := insert(ImportStatePDFPending)
	livePending := insert(ImportStatePDFPending)
	if _, err := DB.Exec(`INSERT INTO jobs (user_id, type, status, extra) VALUES ($1, 'pdf', 'running', jsonb_build_object('doc_id', $2::text))`, userID, livePending); err != nil {
		t.Fatal(err)
	}
	fresh := &Document{FileName: "f.bib", Description: "F", UserID: userID, ImportState: ImportStateWriting}
	if err := InsertDocument(fresh); err != nil {
		t.Fatal(err)
	}

	if _, err := SweepStaleImportStates(10*time.Minute, 15*time.Minute); err != nil {
		t.Fatal(err)
	}
	state := func(id string) string {
		var s string
		DB.QueryRow(`SELECT import_state FROM documents WHERE id = $1`, id).Scan(&s)
		return s
	}
	if s := state(staleWriting); s != "" {
		t.Errorf("stale writing row left as %q", s)
	}
	if s := state(orphanPending); s != "" {
		t.Errorf("pending row with no job left as %q", s)
	}
	if s := state(livePending); s != ImportStatePDFPending {
		t.Errorf("pending row with a running job settled to %q", s)
	}
	if s := state(fresh.ID); s != ImportStateWriting {
		t.Errorf("row being written right now settled to %q", s)
	}
}

func TestCountTypeCandidatesCountsOnlyWorkTheStageDoes(t *testing.T) {
	requireTestDB(t)
	userID := "type-candidates-" + uuid.NewString()
	t.Cleanup(func() { DB.Exec(`DELETE FROM documents WHERE user_id = $1`, userID) })
	before, err := CountTypeCandidates()
	if err != nil {
		t.Fatal(err)
	}
	insert := func(isPaper bool, blob, venueType string) {
		d := &Document{FileName: "x.pdf", Description: "X", UserID: userID, IsResearchPaper: isPaper, PDFBlobName: blob}
		if err := InsertDocument(d); err != nil {
			t.Fatal(err)
		}
		if venueType != "" {
			DB.Exec(`UPDATE documents SET venue_type = $2 WHERE id = $1`, d.ID, venueType)
		}
	}
	insert(false, "blob-report", "") // a stored non-paper PDF: classified from its first page
	insert(true, "", "conference")   // a record to type it from
	insert(true, "blob-paper", "")   // a paper with nothing to go on: left alone
	after, err := CountTypeCandidates()
	if err != nil {
		t.Fatal(err)
	}
	if after-before != 2 {
		t.Fatalf("counted %d new candidates, want 2", after-before)
	}
}
