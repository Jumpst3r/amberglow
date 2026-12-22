package user

import (
	"os"
	"testing"
	"time"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/jobevents"
	"github.com/Jumpst3r/amberglow/backend/jobs"
	"github.com/Jumpst3r/amberglow/backend/testdb"
)

// The library triggers (migration 000099) reach the owner's stream as
// "library" and a shared collection's members as "shared-library", naming the
// collection their membership is on. Bookkeeping writes stay silent, and
// nobody else hears anything.
func TestLibraryChangesReachOwnerAndMembers(t *testing.T) {
	requireTestDB(t)
	streamTestInit.Do(func() {
		os.Setenv("POSTGRES_URL", testdb.DSN(t))
		if jobs.R == nil {
			jobs.Init()
		}
		jobevents.Init()
	})

	const owner, member, stranger = "lib-owner@example.com", "lib-member@example.com", "lib-stranger@example.com"
	var parentID, childID, otherID string
	if err := db.DB.QueryRow(`INSERT INTO collections (owner_id, name) VALUES ($1, 'lib-events-parent') RETURNING id`, owner).Scan(&parentID); err != nil {
		t.Fatalf("seeding collection: %v", err)
	}
	if err := db.DB.QueryRow(`INSERT INTO collections (owner_id, name, parent_id) VALUES ($1, 'lib-events-child', $2) RETURNING id`, owner, parentID).Scan(&childID); err != nil {
		t.Fatalf("seeding subcollection: %v", err)
	}
	if err := db.DB.QueryRow(`INSERT INTO collections (owner_id, name) VALUES ($1, 'lib-events-other') RETURNING id`, owner).Scan(&otherID); err != nil {
		t.Fatalf("seeding second collection: %v", err)
	}
	if _, err := db.DB.Exec(`INSERT INTO collection_members (collection_id, user_id) VALUES ($1, $2)`, parentID, member); err != nil {
		t.Fatalf("seeding membership: %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.DB.Exec(`DELETE FROM documents WHERE user_id = $1`, owner)
		_, _ = db.DB.Exec(`DELETE FROM collections WHERE owner_id = $1`, owner)
	})

	ownerEvents := openEventStream(t, owner)
	memberEvents := openEventStream(t, member)
	strangerEvents := openEventStream(t, stranger)
	for _, ch := range []<-chan sseEvent{ownerEvents, memberEvents, strangerEvents} {
		next(t, ch, "snapshot", func(e sseEvent) bool { return e.name == "snapshot" })
	}

	isLibrary := func(e sseEvent) bool { return e.name == jobevents.TopicLibrary }
	isShared := func(e sseEvent) bool {
		return e.name == jobevents.TopicSharedLibrary && e.data["collection_id"] == parentID
	}

	// A paper filed in the subcollection: the owner's list and the shared
	// list of the collection above it both moved.
	var docID string
	if err := db.DB.QueryRow(`INSERT INTO documents (file_name, user_id, collection_id) VALUES ('lib-events.pdf', $1, $2) RETURNING id`, owner, childID).Scan(&docID); err != nil {
		t.Fatalf("inserting document: %v", err)
	}
	next(t, ownerEvents, "library on insert", isLibrary)
	next(t, memberEvents, "shared-library on insert", isShared)

	// Bookkeeping that leaves updated_at alone is not news.
	if _, err := db.DB.Exec(`UPDATE documents SET dblp_checked_at = NOW() WHERE id = $1`, docID); err != nil {
		t.Fatalf("bookkeeping update: %v", err)
	}
	expectQuiet(t, ownerEvents, isLibrary)

	// An edit is.
	if _, err := db.DB.Exec(`UPDATE documents SET description = 'edited', updated_at = NOW() WHERE id = $1`, docID); err != nil {
		t.Fatalf("editing document: %v", err)
	}
	next(t, ownerEvents, "library on edit", isLibrary)
	next(t, memberEvents, "shared-library on edit", isShared)

	// Linking a paper into a collection reaches that collection's audience.
	var otherDoc string
	if err := db.DB.QueryRow(`INSERT INTO documents (file_name, user_id) VALUES ('lib-events-2.pdf', $1) RETURNING id`, owner).Scan(&otherDoc); err != nil {
		t.Fatalf("inserting second document: %v", err)
	}
	next(t, ownerEvents, "library on second insert", isLibrary)
	if _, err := db.DB.Exec(`INSERT INTO document_collections (document_id, collection_id) VALUES ($1, $2)`, otherDoc, childID); err != nil {
		t.Fatalf("linking document: %v", err)
	}
	next(t, memberEvents, "shared-library on link", isShared)

	// A paper in a collection the member cannot see does not reach them.
	if _, err := db.DB.Exec(`DELETE FROM document_collections WHERE document_id = $1`, otherDoc); err != nil {
		t.Fatalf("unlinking document: %v", err)
	}
	next(t, memberEvents, "shared-library on unlink", isShared)
	if _, err := db.DB.Exec(`UPDATE documents SET collection_id = $2, updated_at = NOW() WHERE id = $1`, otherDoc, otherID); err != nil {
		t.Fatalf("filing second document: %v", err)
	}
	next(t, ownerEvents, "library on refile", isLibrary)
	if _, err := db.DB.Exec(`UPDATE documents SET description = 'private', updated_at = NOW() WHERE id = $1`, otherDoc); err != nil {
		t.Fatalf("editing second document: %v", err)
	}
	next(t, ownerEvents, "library on private edit", isLibrary)
	expectQuiet(t, memberEvents, func(e sseEvent) bool { return e.name == jobevents.TopicSharedLibrary })

	// Moving to the trash.
	if _, err := db.DB.Exec(`UPDATE documents SET deleted_at = NOW() WHERE id = $1`, docID); err != nil {
		t.Fatalf("trashing document: %v", err)
	}
	next(t, ownerEvents, "library on trash", isLibrary)
	next(t, memberEvents, "shared-library on trash", isShared)

	expectQuiet(t, strangerEvents, func(e sseEvent) bool {
		return e.name == jobevents.TopicLibrary || e.name == jobevents.TopicSharedLibrary
	})
}

// expectQuiet fails if an event matching bad arrives within a short window.
func expectQuiet(t *testing.T, events <-chan sseEvent, bad func(sseEvent) bool) {
	t.Helper()
	deadline := time.After(500 * time.Millisecond)
	for {
		select {
		case ev := <-events:
			if bad(ev) {
				t.Fatalf("unexpected event %s %v", ev.name, ev.data)
			}
		case <-deadline:
			return
		}
	}
}

// Saving an answer tells that user's streams, and only theirs, to re-read the
// conversation list.
func TestConversationSavedReachesItsOwner(t *testing.T) {
	requireTestDB(t)
	streamTestInit.Do(func() {
		os.Setenv("POSTGRES_URL", testdb.DSN(t))
		if jobs.R == nil {
			jobs.Init()
		}
		jobevents.Init()
	})
	prev := db.OnConversationSaved
	db.OnConversationSaved = func(id string) { jobevents.PublishTopic(jobevents.TopicConversations, id) }
	t.Cleanup(func() { db.OnConversationSaved = prev })

	const owner, other = "conv-owner@example.com", "conv-other@example.com"
	t.Cleanup(func() { _, _ = db.DB.Exec(`DELETE FROM conversations WHERE user_email = $1`, owner) })

	ownerEvents := openEventStream(t, owner)
	otherEvents := openEventStream(t, other)
	snap := next(t, ownerEvents, "snapshot", func(e sseEvent) bool { return e.name == "snapshot" })
	if topics, _ := snap.data["topics"].([]any); len(topics) != len(streamTopics) {
		t.Fatalf("snapshot topics = %v, want %v", snap.data["topics"], streamTopics)
	}
	next(t, otherEvents, "snapshot", func(e sseEvent) bool { return e.name == "snapshot" })

	if err := db.InsertConversation(&db.Conversation{ID: "11111111-2222-3333-4444-555555555555", UserEmail: owner, Query: "q"}); err != nil {
		t.Fatalf("saving conversation: %v", err)
	}
	next(t, ownerEvents, "conversations", func(e sseEvent) bool { return e.name == jobevents.TopicConversations })
	expectQuiet(t, otherEvents, func(e sseEvent) bool { return e.name == jobevents.TopicConversations })
}
