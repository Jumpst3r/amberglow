package db

import (
	"testing"
)

func TestAutofileRecordsAndSamples(t *testing.T) {
	requireTestDB(t)
	owner := "autofile-owner@example.com"
	cleanup := func() {
		DB.Exec(`DELETE FROM documents WHERE user_id = $1`, owner)
		DB.Exec(`DELETE FROM collections WHERE owner_id = $1`, owner)
		DB.Exec(`DELETE FROM user_preferences WHERE user_id = $1`, owner)
	}
	cleanup()
	t.Cleanup(cleanup)

	col, err := CreateCollectionUnder(owner, "Retrieval", nil)
	if err != nil {
		t.Fatal(err)
	}
	empty, err := CreateCollectionUnder(owner, "Empty", nil)
	if err != nil {
		t.Fatal(err)
	}
	var docIDs []string
	for _, title := range []string{"Dense Passage Retrieval", "ColBERT", "SPLADE", ""} {
		var id string
		if err := DB.QueryRow(`
			INSERT INTO documents (user_id, file_name, description, collection_id)
			VALUES ($1, 'f.pdf', $2, $3) RETURNING id`, owner, title, col.ID).Scan(&id); err != nil {
			t.Fatal(err)
		}
		fileFixtureDocument(t, id, col.ID)
		docIDs = append(docIDs, id)
	}
	// A trashed paper is not an example.
	DB.Exec(`UPDATE documents SET deleted_at = NOW() WHERE id = $1`, docIDs[0])

	samples, err := CollectionSamples([]string{col.ID, empty.ID}, 2)
	if err != nil {
		t.Fatal(err)
	}
	s := samples[col.ID]
	if s.Count != 3 || len(s.Titles) != 2 {
		t.Fatalf("samples = %+v", s)
	}
	for _, title := range s.Titles {
		if title == "Dense Passage Retrieval" {
			t.Fatalf("trashed paper sampled: %+v", s)
		}
	}
	if _, ok := samples[empty.ID]; ok {
		t.Fatalf("empty collection has samples")
	}

	// Mode defaults to suggest, and round-trips.
	if m := GetAutoFileMode(owner); m != AutoFileSuggest {
		t.Fatalf("default mode = %q", m)
	}
	if err := SetAutoFileMode(owner, AutoFileOn); err != nil {
		t.Fatal(err)
	}
	if m := GetAutoFileMode(owner); m != AutoFileOn {
		t.Fatalf("mode = %q", m)
	}

	doc := docIDs[1]
	if err := UpsertDocumentAutofile(DocumentAutofile{
		DocumentID: doc, CollectionID: col.ID, Confidence: "high", Status: AutoFileStatusFiled, Route: "mcp",
	}); err != nil {
		t.Fatal(err)
	}
	rec, err := GetDocumentAutofile(doc)
	if err != nil || rec == nil || rec.CollectionID != col.ID || rec.Status != AutoFileStatusFiled {
		t.Fatalf("rec = %+v, %v", rec, err)
	}
	// Transitions only from the named statuses.
	if ok, _ := SetDocumentAutofileStatus(doc, AutoFileStatusAccepted, AutoFileStatusSuggested); ok {
		t.Fatal("moved a filed record as if it were a suggestion")
	}
	if ok, _ := SetDocumentAutofileStatus(doc, AutoFileStatusReverted, AutoFileStatusFiled); !ok {
		t.Fatal("undo did not apply")
	}

	// A manual move retires a live decision.
	UpsertDocumentAutofile(DocumentAutofile{
		DocumentID: doc, CollectionID: col.ID, Confidence: "medium", Status: AutoFileStatusSuggested,
	})
	if err := MarkAutofileOverridden([]string{doc}); err != nil {
		t.Fatal(err)
	}
	rec, _ = GetDocumentAutofile(doc)
	if rec.Status != AutoFileStatusDismissed {
		t.Fatalf("status after manual move = %q", rec.Status)
	}

	// Deleting the collection keeps the record but forgets the target.
	if _, err := DB.Exec(`DELETE FROM collections WHERE id = $1`, col.ID); err != nil {
		t.Fatal(err)
	}
	rec, _ = GetDocumentAutofile(doc)
	if rec == nil || rec.CollectionID != "" {
		t.Fatalf("rec after collection delete = %+v", rec)
	}
}
