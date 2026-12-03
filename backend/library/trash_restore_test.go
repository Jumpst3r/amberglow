package library

import (
	"testing"

	"github.com/Jumpst3r/amberglow/backend/db"
)

// A paper in the trash keeps its collection so it can be restored into it.
// Deleting that collection must move the trashed paper too, and restoring a
// paper whose collection is gone must recreate it rather than leave a
// text-only ghost: listed, filterable, but impossible to rename, move or
// delete.

func TestDeleteMovesTrashedPapersWithTheLiveOnes(t *testing.T) {
	requireTestDB(t)
	ids := orgTree(t)
	const trashed = "aaaaaaaa-0001-0000-0000-000000000011"
	seedDoc(t, trashed, "Already trashed", ids["related"])
	if err := db.SoftDeleteDocument(trashed, orgOwner); err != nil {
		t.Fatalf("SoftDeleteDocument: %v", err)
	}

	res, err := Delete(orgOwner, "Thesis/Related Work", LiftDocuments)
	if err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if res.Moved != 0 {
		t.Errorf("a trashed paper was counted as moved: %+v", res)
	}
	if got := docPath(t, trashed); got != "Thesis" {
		t.Errorf("the trashed paper still reads %q, want Thesis", got)
	}
	if got := docCollectionID(t, trashed); got != ids["thesis"] {
		t.Errorf("the trashed paper carries collection_id %q, want the parent", got)
	}
	if !trashedAt(t, trashed) {
		t.Error("deleting the collection restored the trashed paper")
	}
}

func TestRestoreRecreatesADeletedCollection(t *testing.T) {
	requireTestDB(t)
	ids := orgTree(t)
	const doc = "aaaaaaaa-0001-0000-0000-000000000012"
	seedDoc(t, doc, "Ghost", ids["teaching"])
	if err := db.SoftDeleteDocument(doc, orgOwner); err != nil {
		t.Fatalf("SoftDeleteDocument: %v", err)
	}
	// The collection disappears from under the trashed paper without the
	// lift, a state trash written by older versions can still be in.
	if err := db.DeleteCollection(ids["teaching"], orgOwner); err != nil {
		t.Fatalf("DeleteCollection: %v", err)
	}

	d, err := db.GetDocument(doc)
	if err != nil {
		t.Fatalf("GetDocument: %v", err)
	}
	path, recreated, err := RestoreDocument(orgOwner, d)
	if err != nil {
		t.Fatalf("RestoreDocument: %v", err)
	}
	if !recreated || path != "Teaching" {
		t.Errorf("RestoreDocument = %q, recreated=%v; want Teaching, true", path, recreated)
	}
	col, err := db.ResolveCollectionPath(orgOwner, "Teaching")
	if err != nil || col == nil {
		t.Fatalf("the collection was not recreated: %v", err)
	}
	if got := docCollectionID(t, doc); got != col.ID {
		t.Errorf("the restored paper carries collection_id %q, want %q", got, col.ID)
	}
	if trashedAt(t, doc) {
		t.Error("the paper is still in the trash")
	}
}

func TestRestoreIntoAnExistingCollectionChangesNothing(t *testing.T) {
	requireTestDB(t)
	ids := orgTree(t)
	const doc = "aaaaaaaa-0001-0000-0000-000000000013"
	seedDoc(t, doc, "Plain", ids["thesis"])
	if err := db.SoftDeleteDocument(doc, orgOwner); err != nil {
		t.Fatalf("SoftDeleteDocument: %v", err)
	}
	d, _ := db.GetDocument(doc)
	path, recreated, err := RestoreDocument(orgOwner, d)
	if err != nil || recreated || path != "Thesis" {
		t.Errorf("RestoreDocument = %q, %v, %v; want Thesis, false, nil", path, recreated, err)
	}
	if got := docCollectionID(t, doc); got != ids["thesis"] {
		t.Errorf("collection_id = %q, want %q", got, ids["thesis"])
	}
}
