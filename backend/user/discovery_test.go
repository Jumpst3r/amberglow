package user

import (
	"os"
	"testing"
	"time"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/discovery"
)

const feedUser = "discovery-feed@example.com"

// requireTestDB connects to the scratch database, skipping when one is not
// configured so `go test ./...` stays runnable without infrastructure. CI
// supplies TEST_POSTGRES_URL from a service container.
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

// seedFeedFixture builds a two-collection library where one collection is
// heavily cited and the other is barely cited at all. It is the shape that
// broke the old surface: "Fringe" produced no discoveries whatsoever, so it
// disappeared from the filter bar as though it did not exist. Under a
// per-collection surface it gets a page of its own, and the citer that touches
// both collections must appear on each page without either page knowing about
// the other.
func seedFeedFixture(t *testing.T) func() {
	t.Helper()

	newCollection := func(name string) string {
		var id string
		if err := db.DB.QueryRow(`
			INSERT INTO collections (owner_id, name) VALUES ($1, $2)
			ON CONFLICT (owner_id, COALESCE(parent_id, '00000000-0000-0000-0000-000000000000'::uuid), name)
			DO UPDATE SET updated_at = NOW()
			RETURNING id`, feedUser, name).Scan(&id); err != nil {
			t.Fatalf("creating collection %q: %v", name, err)
		}
		return id
	}
	mainID := newCollection("Mainline")
	fringeID := newCollection("Fringe")

	addDoc := func(id, title, collection, collectionID string) {
		if _, err := db.DB.Exec(`
			INSERT INTO documents (id, file_name, description, authors, user_id, user_name,
			                       collection, collection_id, pub_year)
			VALUES ($1, $2, $3, 'A. Author', $4, 'Test User', $5, $6, '2019')`,
			id, title+".pdf", title, feedUser, collection, collectionID); err != nil {
			t.Fatalf("seeding document %q: %v", title, err)
		}
	}
	addDoc(docMain1, "Mainline Foundations", "Mainline", mainID)
	addDoc(docMain2, "Mainline Follow-up", "Mainline", mainID)
	addDoc(docFringe, "A Fringe Result", "Fringe", fringeID)

	addCiter := func(docID, doi, title, year string) {
		if _, err := db.DB.Exec(`
			INSERT INTO citing_papers (document_id, citing_doi, title, authors, pub_year, venue)
			VALUES ($1, $2, $3, 'C. Citer', $4, 'A Venue')
			ON CONFLICT (document_id, citing_doi) DO NOTHING`, docID, doi, title, year); err != nil {
			t.Fatalf("seeding citer %q: %v", doi, err)
		}
	}
	// Mainline attracts many strong, recent, multi-overlap citers.
	for _, suffix := range []string{"a", "b", "c", "d", "e"} {
		addCiter(docMain1, "10.9/main-"+suffix, "Mainline citer "+suffix, "2026")
		addCiter(docMain2, "10.9/main-"+suffix, "Mainline citer "+suffix, "2026")
	}
	// Fringe attracts exactly one old, single-overlap citer, plus one recent
	// paper that also cites Mainline.
	addCiter(docFringe, "10.9/fringe", "A quiet fringe citer", "2008")
	addCiter(docFringe, "10.9/both", "A citer of both", "2026")
	addCiter(docMain1, "10.9/both", "A citer of both", "2026")

	return func() {
		db.DB.Exec(`DELETE FROM discovery_insights WHERE user_id = $1`, feedUser)
		db.DB.Exec(`DELETE FROM documents WHERE user_id = $1`, feedUser)
		db.DB.Exec(`DELETE FROM collections WHERE owner_id = $1`, feedUser)
	}
}

const (
	docMain1  = "bbbbbbbb-0002-0000-0000-000000000001"
	docMain2  = "bbbbbbbb-0002-0000-0000-000000000002"
	docFringe = "bbbbbbbb-0002-0000-0000-000000000003"
)

// TestBuildFeedGivesEveryCollectionItsOwnPage is the end-to-end version of the
// reported bug. A barely-cited collection used to vanish; now it has a page,
// and that page holds its citers rather than a share of a pooled feed.
func TestBuildFeedGivesEveryCollectionItsOwnPage(t *testing.T) {
	requireTestDB(t)
	defer seedFeedFixture(t)()

	fringe, resp, err := buildFeed(feedUser, "Fringe")
	if err != nil {
		t.Fatalf("buildFeed(Fringe): %v", err)
	}
	if len(fringe) != 2 {
		t.Fatalf("Fringe feed has %d items, want its 2 citers (%+v)", len(fringe), fringe)
	}
	if resp.Collection.Name != "Fringe" {
		t.Errorf("response collection = %+v, want Fringe", resp.Collection)
	}
	if resp.Collection.Documents != 1 || resp.Collection.WithCitations != 1 {
		t.Errorf("Fringe summary = %+v, want 1 document with citation data", resp.Collection)
	}
	if resp.TotalCandidates != 2 {
		t.Errorf("Fringe pool = %d, want 2", resp.TotalCandidates)
	}

	main, mainResp, err := buildFeed(feedUser, "Mainline")
	if err != nil {
		t.Fatalf("buildFeed(Mainline): %v", err)
	}
	if len(main) != 6 {
		t.Errorf("Mainline feed has %d items, want its 6 citers", len(main))
	}
	if mainResp.Collection.Documents != 2 {
		t.Errorf("Mainline summary = %+v, want 2 documents", mainResp.Collection)
	}
}

// TestBuildFeedNeverMixesCollections is the guarantee the surface exists for.
// The paper citing both collections is counted only against the collection
// being read, and a collection's page never carries another's overlap.
func TestBuildFeedNeverMixesCollections(t *testing.T) {
	requireTestDB(t)
	defer seedFeedFixture(t)()

	find := func(feed []discovery.Item, doi string) *discovery.Item {
		for i := range feed {
			if feed[i].DOI == doi {
				return &feed[i]
			}
		}
		return nil
	}

	fringe, _, err := buildFeed(feedUser, "Fringe")
	if err != nil {
		t.Fatalf("buildFeed(Fringe): %v", err)
	}
	both := find(fringe, "10.9/both")
	if both == nil {
		t.Fatal("the citer of both collections is missing from Fringe")
	}
	if both.Overlap != 1 || len(both.Seeds) != 1 || both.Seeds[0].DocID != docFringe {
		t.Errorf("on Fringe the shared citer reads %+v, want overlap 1 against the Fringe paper alone", both)
	}

	main, _, err := buildFeed(feedUser, "Mainline")
	if err != nil {
		t.Fatalf("buildFeed(Mainline): %v", err)
	}
	both = find(main, "10.9/both")
	if both == nil {
		t.Fatal("the citer of both collections is missing from Mainline")
	}
	if both.Overlap != 1 || len(both.Seeds) != 1 || both.Seeds[0].DocID != docMain1 {
		t.Errorf("on Mainline the shared citer reads %+v, want overlap 1 against the Mainline paper alone", both)
	}

	// Fringe's own citer has no business on Mainline's page.
	if find(main, "10.9/fringe") != nil {
		t.Error("a citer of Fringe alone reached Mainline's feed")
	}
}

// TestBuildFeedRanksStrongerSignalsFirst checks the deterministic ordering
// survives the trip through the handler.
func TestBuildFeedRanksStrongerSignalsFirst(t *testing.T) {
	requireTestDB(t)
	defer seedFeedFixture(t)()

	feed, _, err := buildFeed(feedUser, "Mainline")
	if err != nil {
		t.Fatalf("buildFeed: %v", err)
	}
	if feed[0].Overlap != 2 {
		t.Errorf("feed[0] = %+v, want a two-overlap mainline citer first", feed[0])
	}
	if len(feed[0].Signals) == 0 {
		t.Error("the top recommendation carries no explanation")
	}
	// Nothing has been ranked by the model, so nothing claims to have been.
	for _, it := range feed {
		if it.LLMRelevance != -1 || it.Reason != "" {
			t.Errorf("%s claims an LLM verdict without a ranking pass: %+v", it.DOI, it)
		}
	}
}

// TestBuildFeedRejectsACollectionTheUserCannotSee keeps the endpoint from
// answering for someone else's reading list, and answers a typo the same way so
// it never confirms that a collection exists.
func TestBuildFeedRejectsACollectionTheUserCannotSee(t *testing.T) {
	requireTestDB(t)
	defer seedFeedFixture(t)()

	if _, _, err := buildFeed(feedUser, "Somebody Else's List"); err != errUnknownCollection {
		t.Errorf("buildFeed on an unknown collection = %v, want errUnknownCollection", err)
	}
}

// TestBuildProfileStaysInsideTheCollection is the prompt-side half of the
// isolation guarantee: the papers the model is shown come from the collection
// being ranked and nowhere else.
func TestBuildProfileStaysInsideTheCollection(t *testing.T) {
	requireTestDB(t)
	defer seedFeedFixture(t)()

	p, err := buildProfile(feedUser, "Fringe")
	if err != nil {
		t.Fatalf("buildProfile: %v", err)
	}
	if p.Collection != "Fringe" {
		t.Errorf("profile collection = %q, want Fringe", p.Collection)
	}
	titles := append(append([]string{}, p.RecentTitles...), p.TopTitles...)
	if len(titles) == 0 {
		t.Fatal("profile carries none of the collection's papers")
	}
	for _, title := range titles {
		if title != "A Fringe Result" {
			t.Errorf("profile carries %q, a paper from outside the collection being ranked", title)
		}
	}
}

// TestBuildFeedOnAnEmptyLibrary must not error — a new user opening discovery
// is the most common first visit there is. With no documents at all there is no
// collection to name, so the unfiled bucket is unknown too.
func TestBuildFeedOnAnEmptyLibrary(t *testing.T) {
	requireTestDB(t)

	if _, _, err := buildFeed("nobody-here@example.com", ""); err != errUnknownCollection {
		t.Errorf("buildFeed on an empty library = %v, want errUnknownCollection", err)
	}
}

func TestMarkNewSince(t *testing.T) {
	line := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	feed := []discovery.Item{
		{DiscoveryCandidate: db.DiscoveryCandidate{DOI: "old", FirstSeenAt: line.Add(-time.Hour)}},
		{DiscoveryCandidate: db.DiscoveryCandidate{DOI: "new", FirstSeenAt: line.Add(time.Hour)}},
	}
	var resp discoveryResponse
	markNewSince(feed, &resp, line)
	if feed[0].IsNew || !feed[1].IsNew || resp.NewCount != 1 || resp.PreviousVisitAt == nil {
		t.Errorf("marked %v/%v count %d", feed[0].IsNew, feed[1].IsNew, resp.NewCount)
	}
	var first discoveryResponse
	feed[1].IsNew = false
	markNewSince(feed, &first, time.Time{})
	if feed[1].IsNew || first.NewCount != 0 || first.PreviousVisitAt != nil {
		t.Error("a first visit marked papers new")
	}
}
