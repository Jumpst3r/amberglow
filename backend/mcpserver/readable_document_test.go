package mcpserver

import (
	"os"
	"strings"
	"testing"

	"github.com/Jumpst3r/amberglow/backend/db"
)

const (
	rdOwner    = "mcp-readable-owner@example.com"
	rdReader   = "mcp-readable-reader@example.com"
	rdStranger = "mcp-readable-stranger@example.com"
	rdDoc      = "3d0c0000-0000-4000-8000-0000000000d1"
)

// readableDocument follows the document access rules every route uses: a
// share on any collection the paper is filed in lets an agent read it, a
// trashed paper is "not found" to a collaborator and "in the trash" to its
// owner.
func TestReadableDocumentFollowsDocumentAccess(t *testing.T) {
	dsn := os.Getenv("TEST_POSTGRES_URL")
	if dsn == "" {
		t.Skip("TEST_POSTGRES_URL not set; skipping database integration test")
	}
	if db.DB == nil {
		if err := db.Connect(dsn); err != nil {
			t.Fatal(err)
		}
	}
	cleanup := func() {
		db.DB.Exec(`DELETE FROM documents WHERE user_id = $1`, rdOwner)
		db.DB.Exec(`DELETE FROM collections WHERE owner_id = $1`, rdOwner)
	}
	cleanup()
	t.Cleanup(cleanup)

	var primary, shared string
	for name, dst := range map[string]*string{"Primary": &primary, "Shared": &shared} {
		if err := db.DB.QueryRow(`INSERT INTO collections (owner_id, name) VALUES ($1, $2) RETURNING id`, rdOwner, name).Scan(dst); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.DB.Exec(`INSERT INTO collection_members (collection_id, user_id, permission) VALUES ($1, $2, 'read')`, shared, rdReader); err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB.Exec(`INSERT INTO documents (id, file_name, user_id, user_name, collection_id) VALUES ($1, 'p.pdf', $2, 'O', $3)`, rdDoc, rdOwner, primary); err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB.Exec(`INSERT INTO document_collections (document_id, collection_id) VALUES ($1, $2), ($1, $3)`, rdDoc, primary, shared); err != nil {
		t.Fatal(err)
	}

	if _, searchAs, err := readableDocument(rdReader, rdDoc); err != nil || searchAs != rdOwner {
		t.Errorf("reader through the secondary collection: (%q, %v), want to search as the owner", searchAs, err)
	}
	if _, _, err := readableDocument(rdStranger, rdDoc); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Errorf("stranger: err = %v, want not found", err)
	}

	if _, err := db.DB.Exec(`UPDATE documents SET deleted_at = NOW() WHERE id = $1`, rdDoc); err != nil {
		t.Fatal(err)
	}
	if _, _, err := readableDocument(rdReader, rdDoc); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Errorf("reader on a trashed paper: err = %v, want not found", err)
	}
	if _, _, err := readableDocument(rdOwner, rdDoc); err == nil || !strings.Contains(err.Error(), "trash") {
		t.Errorf("owner on a trashed paper: err = %v, want the trash message", err)
	}
}
