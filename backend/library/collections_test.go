package library

import (
	"errors"
	"os"
	"testing"

	"github.com/Jumpst3r/amberglow/backend/db"
)

// Reshaping a collection is only half done in the collections table: the
// papers below it carry its path as text, and a rename or a move that leaves
// those behind produces a phantom collection holding papers that have already
// moved. These pin the whole operation against a real database, because every
// claim here is about two tables agreeing.

const (
	orgOwner = "org-owner@example.com"
	orgOther = "org-other@example.com"
)

// requireTestDB connects the package to a scratch database and skips when one
// is not configured, so `go test ./...` stays runnable without infrastructure.
// CI sets TEST_POSTGRES_URL against a service container.
func requireTestDB(t *testing.T) {
	t.Helper()
	dsn := os.Getenv("TEST_POSTGRES_URL")
	if dsn == "" {
		t.Skip("TEST_POSTGRES_URL not set; skipping database integration test")
	}
	if db.DB == nil {
		if err := db.Connect(dsn); err != nil {
			t.Fatalf("connecting to the test database: %v", err)
		}
	}
}

// orgTree builds this library and returns the collection ids by key:
//
//	Thesis
//	  Related Work
//	    Seminal
//	Teaching
func orgTree(t *testing.T) map[string]string {
	t.Helper()
	ids := map[string]string{}
	create := func(key, path string) {
		t.Helper()
		col, _, err := CreatePath(orgOwner, path)
		if err != nil {
			t.Fatalf("creating %q: %v", path, err)
		}
		ids[key] = col.ID
	}
	create("thesis", "Thesis")
	create("related", "Thesis/Related Work")
	create("seminal", "Thesis/Related Work/Seminal")
	create("teaching", "Teaching")

	t.Cleanup(func() {
		db.DB.Exec(`DELETE FROM documents WHERE user_id = ANY($1)`, []string{orgOwner, orgOther})
		db.DB.Exec(`DELETE FROM collections WHERE owner_id = ANY($1)`, []string{orgOwner, orgOther})
	})
	return ids
}

// seedDoc files a paper into a collection the way ingestion does: the id for
// every scoped read, and the path for the library's own tabs.
func seedDoc(t *testing.T, docID, title, collectionID string) {
	t.Helper()
	path := ""
	if collectionID != "" {
		var err error
		path, err = db.CollectionPath(collectionID)
		if err != nil {
			t.Fatalf("resolving the path of %s: %v", collectionID, err)
		}
	}
	var colID any
	if collectionID != "" {
		colID = collectionID
	}
	if _, err := db.DB.Exec(`
		INSERT INTO documents (id, file_name, description, authors, user_id, user_name,
		                       collection, collection_id, page_count)
		VALUES ($1, $2, $3, 'A. Author', $4, 'Org Owner', $5, $6, 4)`,
		docID, title+".pdf", title, orgOwner, path, colID); err != nil {
		t.Fatalf("seeding document %q: %v", title, err)
	}
}

func docPath(t *testing.T, docID string) string {
	t.Helper()
	var path string
	if err := db.DB.QueryRow(`SELECT collection FROM documents WHERE id = $1`, docID).Scan(&path); err != nil {
		t.Fatalf("reading the collection of %s: %v", docID, err)
	}
	return path
}

func docCollectionID(t *testing.T, docID string) string {
	t.Helper()
	var id *string
	if err := db.DB.QueryRow(`SELECT collection_id FROM documents WHERE id = $1`, docID).Scan(&id); err != nil {
		t.Fatalf("reading the collection_id of %s: %v", docID, err)
	}
	if id == nil {
		return ""
	}
	return *id
}

func trashedAt(t *testing.T, docID string) bool {
	t.Helper()
	var deleted *string
	if err := db.DB.QueryRow(`SELECT deleted_at::text FROM documents WHERE id = $1`, docID).Scan(&deleted); err != nil {
		t.Fatalf("reading deleted_at of %s: %v", docID, err)
	}
	return deleted != nil
}

func TestValidateName(t *testing.T) {
	for name, wantErr := range map[string]bool{
		"Thesis":         false,
		"Related Work":   false,
		"":               true,
		"__all":          true,
		"OS/Kernel":      true,
		"Thesis/":        true,
		string(longName): true,
	} {
		err := ValidateName(name)
		if wantErr && err == nil {
			t.Errorf("ValidateName(%q) accepted a name it should reject", name)
		}
		if !wantErr && err != nil {
			t.Errorf("ValidateName(%q) = %v, want accepted", name, err)
		}
	}
}

// longName is one rune over the per-level cap.
var longName = func() []rune {
	r := make([]rune, MaxCollectionNameRunes+1)
	for i := range r {
		r[i] = 'a'
	}
	return r
}()

func TestCreatePathMakesEveryMissingLevel(t *testing.T) {
	requireTestDB(t)
	t.Cleanup(func() {
		db.DB.Exec(`DELETE FROM collections WHERE owner_id = $1`, orgOwner)
	})

	col, path, err := CreatePath(orgOwner, "Thesis/Related Work/Seminal")
	if err != nil {
		t.Fatalf("CreatePath: %v", err)
	}
	if path != "Thesis/Related Work/Seminal" {
		t.Errorf("CreatePath returned path %q", path)
	}
	for _, want := range []string{"Thesis", "Thesis/Related Work", "Thesis/Related Work/Seminal"} {
		got, err := db.ResolveCollectionPath(orgOwner, want)
		if err != nil || got == nil {
			t.Errorf("level %q was not created (err=%v)", want, err)
		}
	}

	// Creating it again is the same collection, not a second one beside it.
	again, _, err := CreatePath(orgOwner, "Thesis/Related Work/Seminal")
	if err != nil {
		t.Fatalf("CreatePath (second call): %v", err)
	}
	if again.ID != col.ID {
		t.Errorf("re-creating an existing collection made a new one: %s then %s", col.ID, again.ID)
	}
}

func TestCreatePathRejectsAReservedLevel(t *testing.T) {
	var nameErr *NameError
	if _, _, err := CreatePath(orgOwner, "Thesis/__all"); !errors.As(err, &nameErr) {
		t.Fatalf("CreatePath into a reserved name = %v, want a NameError", err)
	}
}

func TestRenameCarriesTheWholeSubtree(t *testing.T) {
	requireTestDB(t)
	ids := orgTree(t)
	seedDoc(t, "aaaaaaaa-0001-0000-0000-000000000001", "Direct", ids["related"])
	seedDoc(t, "aaaaaaaa-0001-0000-0000-000000000002", "Nested", ids["seminal"])

	res, err := Rename(orgOwner, "Thesis/Related Work", "Prior Art")
	if err != nil {
		t.Fatalf("Rename: %v", err)
	}
	if res.Path != "Thesis/Prior Art" {
		t.Errorf("Rename landed on %q, want Thesis/Prior Art — a rename must not move the collection", res.Path)
	}
	if got := docPath(t, "aaaaaaaa-0001-0000-0000-000000000001"); got != "Thesis/Prior Art" {
		t.Errorf("the paper filed directly in it still reads %q", got)
	}
	if got := docPath(t, "aaaaaaaa-0001-0000-0000-000000000002"); got != "Thesis/Prior Art/Seminal" {
		t.Errorf("the paper nested below it still reads %q", got)
	}
	// The id is what retrieval filters on, and a rename does not change where
	// a paper is filed.
	if got := docCollectionID(t, "aaaaaaaa-0001-0000-0000-000000000002"); got != ids["seminal"] {
		t.Errorf("the rename moved a paper between collections: collection_id is now %s", got)
	}
}

func TestRenameRefusesToMergeWithASibling(t *testing.T) {
	requireTestDB(t)
	orgTree(t)
	if _, _, err := CreatePath(orgOwner, "Thesis/Drafts"); err != nil {
		t.Fatalf("seeding the sibling: %v", err)
	}

	if _, err := Rename(orgOwner, "Thesis/Related Work", "Drafts"); !errors.Is(err, ErrNameTaken) {
		t.Fatalf("renaming onto an existing sibling = %v, want ErrNameTaken", err)
	}
	// Nothing moved.
	if col, err := db.ResolveCollectionPath(orgOwner, "Thesis/Related Work"); err != nil || col == nil {
		t.Error("the refused rename took the collection with it")
	}
}

func TestMoveRenestsTheSubtree(t *testing.T) {
	requireTestDB(t)
	ids := orgTree(t)
	seedDoc(t, "aaaaaaaa-0001-0000-0000-000000000003", "Nested", ids["seminal"])

	res, err := Move(orgOwner, "Thesis/Related Work", &[]string{ids["teaching"]}[0])
	if err != nil {
		t.Fatalf("Move: %v", err)
	}
	if res.Path != "Teaching/Related Work" {
		t.Errorf("Move landed on %q, want Teaching/Related Work", res.Path)
	}
	if got := docPath(t, "aaaaaaaa-0001-0000-0000-000000000003"); got != "Teaching/Related Work/Seminal" {
		t.Errorf("the paper below the moved collection still reads %q", got)
	}

	// And back to the top level.
	if res, err = Move(orgOwner, ids["related"], nil); err != nil {
		t.Fatalf("Move to the top level: %v", err)
	}
	if res.Path != "Related Work" {
		t.Errorf("Move to the top level landed on %q", res.Path)
	}
}

func TestMoveRejectsACycle(t *testing.T) {
	requireTestDB(t)
	ids := orgTree(t)

	if _, err := Move(orgOwner, "Thesis", &[]string{ids["seminal"]}[0]); !errors.Is(err, db.ErrCollectionCycle) {
		t.Fatalf("moving a collection into its own descendant = %v, want ErrCollectionCycle", err)
	}
}

func TestDeleteLiftsPapersIntoTheParent(t *testing.T) {
	requireTestDB(t)
	ids := orgTree(t)
	seedDoc(t, "aaaaaaaa-0001-0000-0000-000000000004", "Direct", ids["related"])
	seedDoc(t, "aaaaaaaa-0001-0000-0000-000000000005", "Nested", ids["seminal"])

	res, err := Delete(orgOwner, "Thesis/Related Work", LiftDocuments)
	if err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if res.Moved != 1 || res.Trashed != 0 {
		t.Errorf("Delete reported moved=%d trashed=%d, want moved=1 trashed=0", res.Moved, res.Trashed)
	}
	if got := docPath(t, "aaaaaaaa-0001-0000-0000-000000000004"); got != "Thesis" {
		t.Errorf("the lifted paper reads %q, want Thesis", got)
	}
	if got := docCollectionID(t, "aaaaaaaa-0001-0000-0000-000000000004"); got != ids["thesis"] {
		t.Errorf("the lifted paper still counts towards %s", got)
	}
	if trashedAt(t, "aaaaaaaa-0001-0000-0000-000000000004") {
		t.Error("a lifted paper was trashed")
	}
	// The sub-collection took its place, and its paper went with it.
	if got := docPath(t, "aaaaaaaa-0001-0000-0000-000000000005"); got != "Thesis/Seminal" {
		t.Errorf("the promoted sub-collection's paper reads %q, want Thesis/Seminal", got)
	}
}

func TestDeleteAtTheTopLevelEmptiesThePapersOut(t *testing.T) {
	requireTestDB(t)
	ids := orgTree(t)
	seedDoc(t, "aaaaaaaa-0001-0000-0000-000000000006", "Lonely", ids["teaching"])

	if _, err := Delete(orgOwner, "Teaching", LiftDocuments); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if got := docPath(t, "aaaaaaaa-0001-0000-0000-000000000006"); got != "" {
		t.Errorf("the paper reads %q, want no collection", got)
	}
	// A paper that keeps the id of the collection it just left goes on
	// counting towards it.
	if got := docCollectionID(t, "aaaaaaaa-0001-0000-0000-000000000006"); got != "" {
		t.Errorf("the paper still carries collection_id %s", got)
	}
}

func TestDeleteCanTrashThePapersInstead(t *testing.T) {
	requireTestDB(t)
	ids := orgTree(t)
	seedDoc(t, "aaaaaaaa-0001-0000-0000-000000000007", "Doomed", ids["teaching"])

	res, err := Delete(orgOwner, "Teaching", TrashDocuments)
	if err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if res.Trashed != 1 {
		t.Errorf("Delete reported trashed=%d, want 1", res.Trashed)
	}
	if !trashedAt(t, "aaaaaaaa-0001-0000-0000-000000000007") {
		t.Error("the paper was not trashed")
	}
}

func TestFileDocumentsCreatesThePathAndWritesBothColumns(t *testing.T) {
	requireTestDB(t)
	orgTree(t)
	seedDoc(t, "aaaaaaaa-0001-0000-0000-000000000008", "Unfiled", "")

	res, err := FileDocuments(orgOwner, []string{"aaaaaaaa-0001-0000-0000-000000000008"}, "Thesis/Experiments")
	if err != nil {
		t.Fatalf("FileDocuments: %v", err)
	}
	if res.Filed != 1 || res.Path != "Thesis/Experiments" {
		t.Fatalf("FileDocuments reported %+v", res)
	}
	if got := docPath(t, "aaaaaaaa-0001-0000-0000-000000000008"); got != "Thesis/Experiments" {
		t.Errorf("the paper reads %q", got)
	}
	if got := docCollectionID(t, "aaaaaaaa-0001-0000-0000-000000000008"); got != res.CollectionID {
		t.Errorf("collection_id is %q, want %q — the text and the id must agree", got, res.CollectionID)
	}

	// Filing it out again clears both.
	if _, err := FileDocuments(orgOwner, []string{"aaaaaaaa-0001-0000-0000-000000000008"}, ""); err != nil {
		t.Fatalf("FileDocuments (out): %v", err)
	}
	if got := docCollectionID(t, "aaaaaaaa-0001-0000-0000-000000000008"); got != "" {
		t.Errorf("a paper filed out of every collection still carries collection_id %s", got)
	}
}

func TestResolveIsScopedToTheOwner(t *testing.T) {
	requireTestDB(t)
	ids := orgTree(t)

	col, err := Resolve(orgOther, ids["thesis"])
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if col != nil {
		t.Error("another user's collection resolved by id")
	}
	if _, err := Rename(orgOther, ids["thesis"], "Mine now"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("renaming another user's collection = %v, want ErrNotFound", err)
	}
}
