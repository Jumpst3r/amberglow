package zotero

import (
	"os"
	"testing"

	"github.com/Jumpst3r/amberglow/backend/db"
)

// An import into a shared collection files into it only while the importer
// may still write there: once the owner removes them, what the import adds
// stays in their own library, unfiled.
func TestImportStopsFilingIntoACollectionTheImporterLeft(t *testing.T) {
	dsn := os.Getenv("TEST_POSTGRES_URL")
	if dsn == "" {
		t.Skip("TEST_POSTGRES_URL not set; skipping database integration test")
	}
	if db.DB == nil {
		if err := db.Connect(dsn); err != nil {
			t.Fatal(err)
		}
	}
	const owner, member = "zotero-filing-owner@example.com", "zotero-filing-member@example.com"
	cleanup := func() {
		_, _ = db.DB.Exec(`DELETE FROM documents WHERE user_id = $1`, member)
		_, _ = db.DB.Exec(`DELETE FROM collections WHERE owner_id IN ($1, $2)`, owner, member)
		_, _ = db.DB.Exec(`DELETE FROM collection_member_removals WHERE user_id = $1`, member)
	}
	cleanup()
	t.Cleanup(cleanup)

	col, err := db.CreateCollection(owner, "Shared target")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB.Exec(`INSERT INTO collection_members (collection_id, user_id, permission) VALUES ($1, $2, 'write')`, col.ID, member); err != nil {
		t.Fatal(err)
	}
	run := &importRun{
		userID: member, userName: "Member", collectionID: col.ID,
		collectionIDs: map[string]string{}, tagIDs: map[string]string{},
		budget: db.NewStorageBudget(member),
	}
	filedIn := func(title string) string {
		t.Helper()
		docID, _, _, err := run.insertReference(Item{Title: title, Year: "2020"}, "")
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

	if got := filedIn("Filed While A Member"); got != col.ID {
		t.Fatalf("while a writer, the paper is filed in %q, want the shared collection", got)
	}
	if err := db.RemoveCollectionMemberByOwner(col.ID, member); err != nil {
		t.Fatal(err)
	}
	if got := filedIn("Filed After Removal"); got != "" {
		t.Fatalf("after removal, the paper is filed in %q, want unfiled", got)
	}
}
