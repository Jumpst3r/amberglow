package refimport

import (
	"testing"

	"github.com/Jumpst3r/amberglow/backend/db"
)

// A reference import into a shared collection, held for review or queued,
// files into it only while the importer may still write there.
func TestReferenceImportStopsFilingIntoACollectionTheImporterCannotWrite(t *testing.T) {
	requireWorkerDB(t)
	const owner, member = "refimport-filing-owner@example.com", "refimport-filing-member@example.com"
	cleanup := func() {
		_, _ = db.DB.Exec(`DELETE FROM documents WHERE user_id = $1`, member)
		_, _ = db.DB.Exec(`DELETE FROM collections WHERE owner_id IN ($1, $2)`, owner, member)
	}
	cleanup()
	t.Cleanup(cleanup)

	col, err := db.CreateCollection(owner, "Shared references")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB.Exec(`INSERT INTO collection_members (collection_id, user_id, permission) VALUES ($1, $2, 'write')`, col.ID, member); err != nil {
		t.Fatal(err)
	}
	filedIn := func(title string) string {
		t.Helper()
		docID, _, err := importEntry(RefEntry{Title: title, Year: "2021"}, "", false, member, "Member", "", col.ID, db.NewStorageBudget(member))
		if err != nil {
			t.Fatal(err)
		}
		// The primary collection and the membership rows must agree.
		var primary string
		var filed int
		if err := db.DB.QueryRow(`
			SELECT COALESCE(collection_id::text, ''),
			       (SELECT COUNT(*) FROM document_collections WHERE document_id = $1)
			FROM documents WHERE id = $1 AND deleted_at IS NULL`, docID).Scan(&primary, &filed); err != nil {
			t.Fatalf("load %s: %v", docID, err)
		}
		if (primary == "") != (filed == 0) {
			t.Fatalf("collection_id %q but %d membership rows", primary, filed)
		}
		return primary
	}

	if got := filedIn("Filed As A Writer"); got != col.ID {
		t.Fatalf("as a writer, the entry is filed in %q, want the shared collection", got)
	}
	// Made a reader: no longer allowed to add papers.
	if _, err := db.DB.Exec(`UPDATE collection_members SET permission = 'read' WHERE collection_id = $1 AND user_id = $2`, col.ID, member); err != nil {
		t.Fatal(err)
	}
	if got := filedIn("Filed As A Reader"); got != "" {
		t.Fatalf("as a reader, the entry is filed in %q, want unfiled", got)
	}
}
