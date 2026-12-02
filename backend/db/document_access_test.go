package db

import (
	"database/sql"
	"errors"
	"testing"
)

// GetDocumentAccessFacts folds the old per-collection permission walk into one
// query; these pin each fact it reports against the cases that walk handled.
func TestGetDocumentAccessFacts(t *testing.T) {
	requireTestDB(t)
	ids := nestTree(t)
	docID := "44444444-0000-0000-0000-0000000000a1"
	seedNestedDoc(t, docID, "Access Paper", ids["seminal"])

	// A read share on Related Work (an ancestor) and a write share on Thesis
	// (further up): the strongest on the path wins.
	if _, err := DB.Exec(`
		INSERT INTO collection_members (collection_id, user_id, permission)
		VALUES ($1, $2, 'read'), ($3, $2, 'write')`,
		ids["related"], nestReader, ids["thesis"]); err != nil {
		t.Fatalf("sharing: %v", err)
	}

	owner, err := GetDocumentAccessFacts(docID, nestOwner)
	if err != nil {
		t.Fatalf("owner facts: %v", err)
	}
	if owner.OwnerID != nestOwner || owner.Deleted || !owner.OwnsCollection || owner.MemberPermission != "" {
		t.Errorf("owner facts = %+v", owner)
	}

	reader, err := GetDocumentAccessFacts(docID, nestReader)
	if err != nil {
		t.Fatalf("reader facts: %v", err)
	}
	if reader.OwnsCollection || reader.MemberPermission != "write" {
		t.Errorf("reader facts = %+v, want inherited write and no collection ownership", reader)
	}

	stranger, err := GetDocumentAccessFacts(docID, nestOther)
	if err != nil {
		t.Fatalf("stranger facts: %v", err)
	}
	if stranger.OwnsCollection || stranger.MemberPermission != "" {
		t.Errorf("stranger facts = %+v", stranger)
	}

	if _, err := DB.Exec(`UPDATE documents SET deleted_at = NOW() WHERE id = $1`, docID); err != nil {
		t.Fatalf("trashing: %v", err)
	}
	trashed, err := GetDocumentAccessFacts(docID, nestOwner)
	if err != nil {
		t.Fatalf("trashed facts: %v", err)
	}
	if !trashed.Deleted {
		t.Errorf("trashed document not reported deleted: %+v", trashed)
	}

	if _, err := GetDocumentAccessFacts("44444444-0000-0000-0000-0000000000ff", nestOwner); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("unknown document: err = %v, want sql.ErrNoRows", err)
	}
}

// A collaborator's upload into a collection the caller owns makes the caller
// a collection owner of that paper.
func TestGetDocumentAccessFactsCollectionOwner(t *testing.T) {
	requireTestDB(t)
	ids := nestTree(t)
	docID := "44444444-0000-0000-0000-0000000000a2"
	if _, err := DB.Exec(`
		INSERT INTO documents (id, file_name, description, authors, user_id, user_name, collection, collection_id, page_count)
		VALUES ($1, 'x.pdf', 'X', 'A', $2, 'Other', 'Thesis', $3, 1)`,
		docID, nestOther, ids["thesis"]); err != nil {
		t.Fatalf("seeding: %v", err)
	}
	fileFixtureDocument(t, docID, ids["thesis"])
	f, err := GetDocumentAccessFacts(docID, nestOwner)
	if err != nil {
		t.Fatalf("facts: %v", err)
	}
	if f.OwnerID != nestOther || !f.OwnsCollection {
		t.Errorf("facts = %+v, want uploader %s and collection ownership", f, nestOther)
	}
}

func TestGetDocumentHeader(t *testing.T) {
	requireTestDB(t)
	ids := nestTree(t)
	docID := "44444444-0000-0000-0000-0000000000a3"
	seedNestedDoc(t, docID, "Header Paper", ids["thesis"])
	d, err := GetDocumentHeader(docID)
	if err != nil {
		t.Fatalf("GetDocumentHeader: %v", err)
	}
	if d.ID != docID || d.FileName != "Header Paper.pdf" || d.UserID != nestOwner || d.DeletedAt != nil {
		t.Errorf("header = %+v", d)
	}
	if _, err := GetDocumentHeader("44444444-0000-0000-0000-0000000000fe"); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("unknown document: err = %v", err)
	}
}
