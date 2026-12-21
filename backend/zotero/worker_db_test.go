package zotero

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Jumpst3r/amberglow/backend/db"
)

// TestInsertReferenceWritesTheExport checks the row an imported Zotero item
// becomes, against a real database: metadata, the recreated collection tree,
// tags, the pinned citation key and the sanitised note.
func TestInsertReferenceWritesTheExport(t *testing.T) {
	dsn := os.Getenv("TEST_POSTGRES_URL")
	if dsn == "" {
		t.Skip("TEST_POSTGRES_URL not set; skipping database integration test")
	}
	if db.DB == nil {
		if err := db.Connect(dsn); err != nil {
			t.Fatal(err)
		}
	}
	user := "zotero-worker-test@example.com"
	cleanup := func() {
		_, _ = db.DB.Exec(`DELETE FROM documents WHERE user_id = $1`, user)
		_, _ = db.DB.Exec(`DELETE FROM collections WHERE owner_id = $1`, user)
		_, _ = db.DB.Exec(`DELETE FROM tags WHERE user_id = $1`, user)
	}
	cleanup()
	t.Cleanup(cleanup)

	items, err := Parse(strings.NewReader(fullExport))
	if err != nil {
		t.Fatal(err)
	}
	run := &importRun{
		userID: user, userName: "Test", collectionName: "Imported",
		keepCollections: true, importNotes: true,
		collectionIDs: map[string]string{}, tagIDs: map[string]string{},
		budget: db.NewStorageBudget(user),
	}
	docID, _, primaryPath, err := run.insertReference(items[0], "")
	if err != nil {
		t.Fatal(err)
	}
	if primaryPath != "Imported/Thesis/History-Origins" {
		t.Errorf("primary collection path = %q", primaryPath)
	}
	doc, err := db.GetDocument(docID)
	if err != nil || doc == nil {
		t.Fatalf("load: %v", err)
	}
	if doc.Description != "Notes on the Analytical Engine" || doc.DOI != "10.1000/ae.1843" || doc.Venue != "Scientific Memoirs" ||
		doc.PubYear != "1843" || doc.Pages != "666-731" || doc.Volume != "3" || doc.Publisher != "Taylor" || doc.CitationKey != "lovelace1843notes" {
		t.Errorf("row: %+v", doc)
	}
	if doc.HasPDF != nil && *doc.HasPDF {
		t.Error("a reference should have no PDF")
	}
	tags, _ := db.ListTagsForDocument(doc.UserID, docID)
	if len(tags) != 1 || tags[0].Name != "reading-group" {
		t.Errorf("tags: %+v", tags)
	}
	cols, _ := db.DocumentCollectionIDs(docID)
	if len(cols) != 1 {
		t.Errorf("collections: %v", cols)
	}
	_, html, _, _, err := db.GetDocumentNotes(docID)
	if err != nil || html != "<p>my note</p>" {
		t.Errorf("notes = %q (%v)", html, err)
	}

	// A second paper claiming the same key keeps the row and leaves the key
	// for the exporter.
	dupe := items[1]
	dupe.CitationKey = "lovelace1843notes"
	id2, _, path2, err := run.insertReference(dupe, "")
	if err != nil {
		t.Fatal(err)
	}
	if path2 != "Imported/Thesis" {
		t.Errorf("second item's collection = %q", path2)
	}
	if d2, _ := db.GetDocument(id2); d2 == nil || d2.CitationKey == "lovelace1843notes" {
		t.Errorf("taken key reassigned: %+v", d2)
	}
}

// TestInsertReferenceRestoresSidecarHighlights re-imports a paper from this
// app's own account export: its highlights come back as highlights from
// amberglow.json, and the read-only "Highlights" note written for Zotero is
// not imported a second time as notes.
func TestInsertReferenceRestoresSidecarHighlights(t *testing.T) {
	dsn := os.Getenv("TEST_POSTGRES_URL")
	if dsn == "" {
		t.Skip("TEST_POSTGRES_URL not set; skipping database integration test")
	}
	if db.DB == nil {
		if err := db.Connect(dsn); err != nil {
			t.Fatal(err)
		}
	}
	user := "zotero-sidecar-test@example.com"
	cleanup := func() {
		_, _ = db.DB.Exec(`DELETE FROM documents WHERE user_id = $1`, user)
	}
	cleanup()
	t.Cleanup(cleanup)

	const oldID = "0ld00000-0000-4000-8000-000000000001"
	dir := t.TempDir()
	sidecarJSON := `{"version": 2, "highlights": [
		{"document_id": "` + oldID + `", "selected_text": "weaves algebraic patterns", "color": "teal", "style": "underline",
		 "note": "key idea", "page_number": 4, "context_before": "the engine", "context_after": "just as"},
		{"document_id": "someone-else", "selected_text": "not this paper"}
	]}`
	if err := os.WriteFile(filepath.Join(dir, SidecarFile), []byte(sidecarJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	sc, err := LoadSidecar(dir)
	if err != nil || sc == nil {
		t.Fatalf("load sidecar: %v", err)
	}
	if none, err := LoadSidecar(t.TempDir()); none != nil || err != nil {
		t.Errorf("a plain Zotero export has no sidecar: %v %v", none, err)
	}

	run := &importRun{
		userID: user, userName: "Test", importNotes: true, sidecar: sc,
		collectionIDs: map[string]string{}, tagIDs: map[string]string{},
		budget: db.NewStorageBudget(user),
	}
	it := Item{
		ID:    "#item_" + oldID,
		Title: "Notes on the Analytical Engine",
		Notes: []string{"<p>my note</p>", `<h1 ` + HighlightsNoteMarker + `>Highlights</h1><blockquote><p>weaves</p></blockquote>`},
	}
	docID, _, _, err := run.insertReference(it, "")
	if err != nil {
		t.Fatal(err)
	}
	hs, err := db.ListHighlightsByDocument(docID, user)
	if err != nil {
		t.Fatal(err)
	}
	if len(hs) != 1 {
		t.Fatalf("highlights = %+v", hs)
	}
	h := hs[0]
	if h.SelectedText != "weaves algebraic patterns" || h.Color != "teal" || h.Style != "underline" || h.Note != "key idea" ||
		h.PageNumber != 4 || h.ContextBefore != "the engine" || h.ContextAfter != "just as" {
		t.Errorf("highlight = %+v", h)
	}
	_, html, _, _, err := db.GetDocumentNotes(docID)
	if err != nil || html != "<p>my note</p>" {
		t.Errorf("notes = %q (%v)", html, err)
	}
}

// TestImportedRowStaysHiddenUntilWhole checks that a row is out of the
// library list while the importer fills it in, and in it, settled, once the
// item's import is done.
func TestImportedRowStaysHiddenUntilWhole(t *testing.T) {
	dsn := os.Getenv("TEST_POSTGRES_URL")
	if dsn == "" {
		t.Skip("TEST_POSTGRES_URL not set; skipping database integration test")
	}
	if db.DB == nil {
		if err := db.Connect(dsn); err != nil {
			t.Fatal(err)
		}
	}
	user := "zotero-import-state-test@example.com"
	cleanup := func() {
		_, _ = db.DB.Exec(`DELETE FROM documents WHERE user_id = $1`, user)
		_, _ = db.DB.Exec(`DELETE FROM collections WHERE owner_id = $1`, user)
	}
	cleanup()
	t.Cleanup(cleanup)
	listed := func(id string) (db.Document, bool) {
		docs, err := db.ListDocumentsByUserID(user)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range docs {
			if d.ID == id {
				return d, true
			}
		}
		return db.Document{}, false
	}
	run := &importRun{
		userID: user, userName: "Test", collectionName: "Imported",
		collectionIDs: map[string]string{}, tagIDs: map[string]string{},
		budget: db.NewStorageBudget(user),
	}

	// Mid-import: inserted, not yet settled.
	docID, _, _, err := run.insertReference(Item{Title: "Half Written", Year: "2020"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := listed(docID); ok {
		t.Fatal("a row still being written is in the library list")
	}

	// A whole item import with no PDF (a web page, so no upstream lookup).
	res := run.importItem(context.Background(), Item{Title: "A Saved Page", ItemType: "webpage", URL: "https://example.com/page"})
	if res.outcome != outcomeReference {
		t.Fatalf("outcome = %v (%v)", res.outcome, res.err)
	}
	docs, _ := db.ListDocumentsByUserID(user)
	var found *db.Document
	for i := range docs {
		if docs[i].Description == "A Saved Page" {
			found = &docs[i]
		}
	}
	if found == nil || found.ImportState != "" {
		t.Fatalf("imported row: %+v", found)
	}
}
