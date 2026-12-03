package user

import (
	"testing"
	"time"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/discovery"
)

const sweepUser = "discovery-sweep@example.com"

// seedSweepFixture builds one library with two collections that differ only in
// whether they are worth ranking:
//
//	Broad  — 3 papers and 6 unowned citers, comfortably over both bars
//	Slim   — 1 paper and 1 citer, which is not a subject the model can judge
//
// Its point is that the sweeper spends model calls on the first and not on the
// second, from the same pass over the same library.
func seedSweepFixture(t *testing.T) func() {
	t.Helper()

	if _, err := db.DB.Exec(`
		INSERT INTO users (user_id, username, status, approved_at)
		VALUES ($1, 'Sweep User', 'approved', NOW())
		ON CONFLICT (user_id) DO UPDATE SET status = 'approved'`, sweepUser); err != nil {
		t.Fatalf("seeding the user: %v", err)
	}

	newCollection := func(name string) string {
		var id string
		if err := db.DB.QueryRow(`
			INSERT INTO collections (owner_id, name) VALUES ($1, $2)
			ON CONFLICT (owner_id, COALESCE(parent_id, '00000000-0000-0000-0000-000000000000'::uuid), name)
			DO UPDATE SET updated_at = NOW()
			RETURNING id`, sweepUser, name).Scan(&id); err != nil {
			t.Fatalf("creating collection %q: %v", name, err)
		}
		return id
	}
	broadID := newCollection("Broad")
	slimID := newCollection("Slim")

	addDoc := func(id, title, collection, collectionID string) {
		if _, err := db.DB.Exec(`
			INSERT INTO documents (id, file_name, description, authors, user_id, user_name,
			                       collection, collection_id, pub_year)
			VALUES ($1, $2, $3, 'A. Author', $4, 'Sweep User', $5, $6, '2019')`,
			id, title+".pdf", title, sweepUser, collection, collectionID); err != nil {
			t.Fatalf("seeding document %q: %v", title, err)
		}
	}
	addDoc(docBroad1, "Broad Foundations", "Broad", broadID)
	addDoc(docBroad2, "Broad Follow-up", "Broad", broadID)
	addDoc(docBroad3, "Broad Survey", "Broad", broadID)
	addDoc(docSlim, "A Slim Result", "Slim", slimID)

	addCiter := func(docID, doi, title string) {
		if _, err := db.DB.Exec(`
			INSERT INTO citing_papers (document_id, citing_doi, title, authors, pub_year, venue)
			VALUES ($1, $2, $3, 'C. Citer', '2026', 'A Venue')
			ON CONFLICT (document_id, citing_doi) DO NOTHING`, docID, doi, title); err != nil {
			t.Fatalf("seeding citer %q: %v", doi, err)
		}
	}
	for _, suffix := range []string{"a", "b", "c", "d", "e", "f"} {
		addCiter(docBroad1, "10.8/broad-"+suffix, "Broad citer "+suffix)
	}
	addCiter(docSlim, "10.8/slim", "The one slim citer")

	return func() {
		db.DB.Exec(`DELETE FROM discovery_ranking_queue WHERE user_id = $1`, sweepUser)
		db.DB.Exec(`DELETE FROM discovery_insights WHERE user_id = $1`, sweepUser)
		db.DB.Exec(`DELETE FROM documents WHERE user_id = $1`, sweepUser)
		db.DB.Exec(`DELETE FROM collections WHERE owner_id = $1`, sweepUser)
		db.DB.Exec(`DELETE FROM users WHERE user_id = $1`, sweepUser)
	}
}

const (
	docBroad1 = "cccccccc-0002-0000-0000-000000000001"
	docBroad2 = "cccccccc-0002-0000-0000-000000000002"
	docBroad3 = "cccccccc-0002-0000-0000-000000000003"
	docSlim   = "cccccccc-0002-0000-0000-000000000004"
)

// queuedCollections is what the sweeper left behind for one user.
func queuedCollections(t *testing.T, userID string) map[string]bool {
	t.Helper()
	inQueue, err := db.ListQueuedDiscoveryRankings(userID)
	if err != nil {
		t.Fatalf("ListQueuedDiscoveryRankings: %v", err)
	}
	return inQueue
}

// The sweep is what takes ranking off the reader's hot path: by the time
// anyone opens the discovery page, the collection worth ranking is already
// queued or done. It also has to be selective — a library is mostly small
// collections, and queueing all of them would spend a model call each to
// reproduce the deterministic feed.
func TestSweepQueuesTheCollectionsWorthRanking(t *testing.T) {
	requireTestDB(t)
	defer seedSweepFixture(t)()

	if n := enqueueDueCollections(sweepUser, time.Now()); n != 1 {
		t.Fatalf("the sweep queued %d collections, want only the one over the bar", n)
	}
	inQueue := queuedCollections(t, sweepUser)
	if !inQueue["Broad"] {
		t.Error("Broad was not queued, so nobody will rank it until someone opens it")
	}
	if inQueue["Slim"] {
		t.Error("Slim was queued; a one-paper collection does not need a model to order two rows")
	}
}

// The sweep runs hourly and library changes enqueue on top of it, so it has to
// be idempotent: a collection already waiting is not a collection to queue
// again.
func TestSweepDoesNotRequeueWhatIsAlreadyWaiting(t *testing.T) {
	requireTestDB(t)
	defer seedSweepFixture(t)()

	if n := enqueueDueCollections(sweepUser, time.Now()); n != 1 {
		t.Fatalf("first sweep queued %d collections, want 1", n)
	}
	if n := enqueueDueCollections(sweepUser, time.Now()); n != 0 {
		t.Errorf("second sweep queued %d collections, want 0", n)
	}

	// Including one that has failed and is serving out its backoff: the queue
	// row is the record that this collection has been asked about.
	if err := db.RetryDiscoveryRanking(sweepUser, "Broad", "model unavailable", time.Hour); err != nil {
		t.Fatalf("RetryDiscoveryRanking: %v", err)
	}
	if n := enqueueDueCollections(sweepUser, time.Now()); n != 0 {
		t.Errorf("sweep queued %d collections during a backoff, want 0", n)
	}
}

// Once a ranking exists, the sweep leaves the collection alone until something
// actually changes — otherwise every hourly sweep would rebuild the feed of
// every collection in every library to conclude nothing.
func TestSweepLeavesAFreshRankingAlone(t *testing.T) {
	requireTestDB(t)
	defer seedSweepFixture(t)()

	if err := db.SaveDiscoveryInsights(sweepUser, "Broad", []byte(`{"picks":{}}`), "gpt-test"); err != nil {
		t.Fatalf("SaveDiscoveryInsights: %v", err)
	}
	if n := enqueueDueCollections(sweepUser, time.Now()); n != 0 {
		t.Fatalf("sweep queued %d collections behind a fresh ranking, want 0", n)
	}

	// A week later it is due again, whether or not anything about the
	// collection moved: the recency signals underneath it have.
	later := time.Now().Add(discovery.RankingMaxAge + time.Hour)
	if n := enqueueDueCollections(sweepUser, later); n != 1 {
		t.Errorf("sweep queued %d collections after a week, want the weekly refresh", n)
	}
}

// A collection can look due at sweep time and have nothing to rank by the time
// the worker reaches it — the reader hid the last candidate, or imported it.
// The pass has to settle that collection rather than hand it back, or the
// sweeper and the worker trade the same non-answer every hour for ever.
func TestARankingPassWithNothingToRankParksItself(t *testing.T) {
	requireTestDB(t)
	defer seedSweepFixture(t)()

	newCollection := func(name string) string {
		var id string
		if err := db.DB.QueryRow(`
			INSERT INTO collections (owner_id, name) VALUES ($1, $2)
			ON CONFLICT (owner_id, COALESCE(parent_id, '00000000-0000-0000-0000-000000000000'::uuid), name)
			DO UPDATE SET updated_at = NOW()
			RETURNING id`, sweepUser, name).Scan(&id); err != nil {
			t.Fatalf("creating collection %q: %v", name, err)
		}
		return id
	}
	quietID := newCollection("Quiet")
	if _, err := db.DB.Exec(`
		INSERT INTO documents (id, file_name, description, authors, user_id, user_name,
		                       collection, collection_id, pub_year)
		VALUES ($1, 'quiet.pdf', 'Nobody cites this', 'A. Author', $2, 'Sweep User', 'Quiet', $3, '2019')`,
		docQuiet, sweepUser, quietID); err != nil {
		t.Fatalf("seeding the quiet document: %v", err)
	}

	if err := db.EnqueueDiscoveryRanking(sweepUser, "Quiet", "grown", false); err != nil {
		t.Fatalf("EnqueueDiscoveryRanking: %v", err)
	}
	batch, err := db.ClaimDiscoveryRankingBatch(10, "test-replica")
	if err != nil || len(batch) != 1 {
		t.Fatalf("claimed %d passes (%v), want 1", len(batch), err)
	}

	runRankingPass(batch[0])

	// Parked, not dropped: the row is what keeps the next sweep from asking the
	// same question again.
	if !queuedCollections(t, sweepUser)["Quiet"] {
		t.Fatal("the pass dropped its queue row; the next sweep would queue the same empty collection")
	}
	if due, err := db.ClaimDiscoveryRankingBatch(10, "test-replica"); err != nil || len(due) != 0 {
		t.Errorf("claimed %d parked passes (%v), want 0", len(due), err)
	}
}

const docQuiet = "cccccccc-0002-0000-0000-000000000005"
