package db

import (
	"database/sql"
	"testing"
	"time"
)

// The library's "New" marker is the absence of documents.opened_at, so these
// tests pin the two halves of that: a freshly ingested paper must arrive
// unopened, and the write that clears the marker must be idempotent, reach
// every paper the library list shows, and reach nothing else.

const (
	openedOwner  = "opened-owner@example.com"
	openedFriend = "opened-friend@example.com"

	docOwnUpload   = "aaaaaaaa-0000-4000-8000-000000000001"
	docCollabInMy  = "aaaaaaaa-0000-4000-8000-000000000002"
	docTheirShared = "aaaaaaaa-0000-4000-8000-000000000003"
)

// seedOpenedFixture builds the three ways a paper can reach a reader's screen:
// their own upload, a collaborator's upload into a collection they own (which
// their library list shows, so its marker must be clearable), and a paper in a
// collection shared *with* them (which belongs to another library).
func seedOpenedFixture(t *testing.T) func() {
	t.Helper()

	collection := func(owner, name string) string {
		var id string
		if err := DB.QueryRow(`
			INSERT INTO collections (owner_id, name) VALUES ($1, $2)
			ON CONFLICT (owner_id, COALESCE(parent_id, '00000000-0000-0000-0000-000000000000'::uuid), name)
			DO UPDATE SET updated_at = NOW()
			RETURNING id`, owner, name).Scan(&id); err != nil {
			t.Fatalf("creating collection %q: %v", name, err)
		}
		return id
	}
	mine := collection(openedOwner, "Opened Mine")
	theirs := collection(openedFriend, "Opened Theirs")

	if _, err := DB.Exec(`
		INSERT INTO collection_members (collection_id, user_id, permission)
		VALUES ($1, $2, 'read') ON CONFLICT DO NOTHING`, theirs, openedOwner); err != nil {
		t.Fatalf("joining the shared collection: %v", err)
	}

	doc := func(id, title, uploader, collectionName, collectionID string) {
		if _, err := DB.Exec(`
			INSERT INTO documents (id, file_name, description, authors, user_id, user_name,
			                       collection, collection_id, page_count)
			VALUES ($1, $2, $3, 'A. Author', $4, 'Test User', $5, $6, 10)`,
			id, title+".pdf", title, uploader, collectionName, collectionID); err != nil {
			t.Fatalf("seeding document %q: %v", title, err)
		}
		fileFixtureDocument(t, id, collectionID)
	}

	doc(docOwnUpload, "My Own Paper", openedOwner, "Opened Mine", mine)
	doc(docCollabInMy, "Their Paper On My Shelf", openedFriend, "Opened Mine", mine)
	doc(docTheirShared, "Their Paper On Their Shelf", openedFriend, "Opened Theirs", theirs)

	return func() {
		DB.Exec(`DELETE FROM documents WHERE id = ANY($1)`,
			[]string{docOwnUpload, docCollabInMy, docTheirShared})
		DB.Exec(`DELETE FROM collection_members WHERE user_id = $1`, openedOwner)
		DB.Exec(`DELETE FROM collections WHERE owner_id = ANY($1)`,
			[]string{openedOwner, openedFriend})
	}
}

func openedAt(t *testing.T, docID string) *time.Time {
	t.Helper()
	var at *time.Time
	if err := DB.QueryRow(`SELECT opened_at FROM documents WHERE id = $1`, docID).Scan(&at); err != nil {
		t.Fatalf("reading opened_at for %s: %v", docID, err)
	}
	return at
}

// A paper that arrives already stamped as opened could never be marked new, so
// the column must carry no default — the backfill in the migration is a
// one-off for the papers that predate it, not a rule for new ones.
func TestFreshDocumentsArriveUnopened(t *testing.T) {
	requireTestDB(t)
	cleanup := seedOpenedFixture(t)
	defer cleanup()

	if at := openedAt(t, docOwnUpload); at != nil {
		t.Errorf("a freshly inserted document has opened_at = %v, want NULL", at)
	}

	docs, err := ListDocumentsByUserID(openedOwner)
	if err != nil {
		t.Fatalf("ListDocumentsByUserID: %v", err)
	}
	for _, d := range docs {
		if d.ID == docOwnUpload && d.OpenedAt != nil {
			t.Errorf("the library list reports opened_at = %v for an unopened paper, want nil", d.OpenedAt)
		}
	}
}

func TestMarkDocumentOpenedKeepsTheFirstOpen(t *testing.T) {
	requireTestDB(t)
	cleanup := seedOpenedFixture(t)
	defer cleanup()

	if err := MarkDocumentOpened(docOwnUpload, openedOwner); err != nil {
		t.Fatalf("MarkDocumentOpened: %v", err)
	}
	first := openedAt(t, docOwnUpload)
	if first == nil {
		t.Fatal("opened_at is still NULL after marking the paper opened")
	}

	// The marker answers "have I looked at this yet?", so opening the paper
	// again must not rewrite the answer.
	time.Sleep(5 * time.Millisecond)
	if err := MarkDocumentOpened(docOwnUpload, openedOwner); err != nil {
		t.Fatalf("MarkDocumentOpened (second call): %v", err)
	}
	if second := openedAt(t, docOwnUpload); second == nil || !second.Equal(*first) {
		t.Errorf("opened_at moved from %v to %v on a second open; the first open is the one kept", first, second)
	}
}

// Every paper the library list shows carries the marker, so every one of them
// must be able to clear it — including a collaborator's upload into a
// collection the reader owns, which ListDocumentsByUserID returns.
func TestMarkDocumentOpenedCoversTheWholeLibraryList(t *testing.T) {
	requireTestDB(t)
	cleanup := seedOpenedFixture(t)
	defer cleanup()

	if err := MarkDocumentOpened(docCollabInMy, openedOwner); err != nil {
		t.Errorf("MarkDocumentOpened on a collaborator's upload into an owned collection: %v", err)
	}
	if at := openedAt(t, docCollabInMy); at == nil {
		t.Error("opened_at is still NULL for a paper the reader's own library list shows")
	}
}

// opened_at belongs to the library that owns the row. A reader looking at a
// collection shared with them is not that library, and the list does not offer
// them the marker either.
func TestMarkDocumentOpenedRefusesAnotherLibrarysPaper(t *testing.T) {
	requireTestDB(t)
	cleanup := seedOpenedFixture(t)
	defer cleanup()

	if err := MarkDocumentOpened(docTheirShared, openedOwner); err != sql.ErrNoRows {
		t.Errorf("MarkDocumentOpened on a paper shared with the reader = %v, want sql.ErrNoRows", err)
	}
	if at := openedAt(t, docTheirShared); at != nil {
		t.Errorf("the owner's opened_at was written by a reader they shared with: %v", at)
	}
}

// A paper being read has plainly been opened, whichever surface reported the
// progress — so the marker clears even when no open was announced separately.
func TestReadingProgressSettlesOpenedAt(t *testing.T) {
	requireTestDB(t)
	cleanup := seedOpenedFixture(t)
	defer cleanup()

	if err := UpdateReadingProgress(docOwnUpload, openedOwner, 3); err != nil {
		t.Fatalf("UpdateReadingProgress: %v", err)
	}
	first := openedAt(t, docOwnUpload)
	if first == nil {
		t.Fatal("recording reading progress left opened_at NULL")
	}

	time.Sleep(5 * time.Millisecond)
	if err := UpdateReadingProgress(docOwnUpload, openedOwner, 5); err != nil {
		t.Fatalf("UpdateReadingProgress (further reading): %v", err)
	}
	if second := openedAt(t, docOwnUpload); second == nil || !second.Equal(*first) {
		t.Errorf("opened_at moved from %v to %v as reading continued; only the first open is stored", first, second)
	}
}
