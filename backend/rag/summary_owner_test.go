package rag

import (
	"context"
	"testing"

	"github.com/Jumpst3r/amberglow/backend/db"
)

// A collaborator's summary of a shared paper reads the owner's chunks: they
// are indexed under the owner, and the collaborator's own id finds none.
func TestSummaryReadsTheOwnersChunks(t *testing.T) {
	requireCrossrefTestDB(t)
	const (
		owner = "summary-owner@example.com"
		docID = "5a0e0001-0000-4000-8000-000000000001"
	)
	cleanup := func() { db.DB.Exec(`DELETE FROM documents WHERE id = $1`, docID) }
	cleanup()
	t.Cleanup(cleanup)
	if _, err := db.DB.Exec(`INSERT INTO documents (id, file_name, user_id, user_name) VALUES ($1, 's.pdf', $2, 'O')`, docID, owner); err != nil {
		t.Fatal(err)
	}
	if _, chunkOwner := withDocumentContentConsent(context.Background(), docID, "summary-reader@example.com"); chunkOwner != owner {
		t.Errorf("chunk owner for a collaborator = %q, want %q", chunkOwner, owner)
	}
	if _, chunkOwner := withDocumentContentConsent(context.Background(), "5a0e0001-0000-4000-8000-0000000000ff", "summary-reader@example.com"); chunkOwner != "summary-reader@example.com" {
		t.Errorf("chunk owner for an unknown paper = %q, want the requester", chunkOwner)
	}
}
