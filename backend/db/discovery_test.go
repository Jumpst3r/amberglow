package db

import (
	"encoding/json"
	"reflect"
	"testing"
)

const (
	discOwner  = "discovery-owner@example.com"
	discFriend = "discovery-friend@example.com"
)

// seedDiscoveryFixture builds a library that exercises every way a document can
// become part of "your library", because one bug this fixture guards is a
// collection whose papers are cited and which still never appeared:
//
//	Robotics  — owned collection, two papers, one of them uploaded by the owner
//	Vision    — owned collection, paper uploaded by a collaborator
//	Shared    — a collaborator's collection the owner has joined
//	(unfiled) — a paper in no collection at all
//
// The two Robotics papers deliberately share a title, which is what broke seed
// attribution when titles were aggregated as a parallel list.
func seedDiscoveryFixture(t *testing.T) func() {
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
	robotics := collection(discOwner, "Robotics")
	vision := collection(discOwner, "Vision")
	shared := collection(discFriend, "Shared")

	if _, err := DB.Exec(`
		INSERT INTO collection_members (collection_id, user_id, permission)
		VALUES ($1, $2, 'read') ON CONFLICT DO NOTHING`, shared, discOwner); err != nil {
		t.Fatalf("joining the shared collection: %v", err)
	}

	doc := func(id, title, uploader, collectionName, collectionID, doi string) {
		var cid any
		if collectionID != "" {
			cid = collectionID
		}
		if _, err := DB.Exec(`
			INSERT INTO documents (id, file_name, description, authors, user_id, user_name,
			                       collection, collection_id, doi, pub_year)
			VALUES ($1, $2, $3, 'A. Author', $4, 'Test User', $5, $6, $7, '2020')`,
			id, title+".pdf", title, uploader, collectionName, cid, doi); err != nil {
			t.Fatalf("seeding document %q: %v", title, err)
		}
		fileFixtureDocument(t, id, collectionID)
	}

	// Same title twice inside one collection — the alignment trap.
	doc(docRobotics, "Grasping in Clutter", discOwner, "Robotics", robotics, "10.5555/robotics")
	doc(docRobotics2, "Grasping in Clutter", discFriend, "Robotics", robotics, "10.5555/robotics-2")
	doc(docVision, "Segmenting in Clutter", discFriend, "Vision", vision, "10.5555/vision")
	doc(docShared, "Fleet Coordination", discFriend, "Shared", shared, "10.5555/shared")
	doc(docUnfiled, "A Loose Note", discOwner, "", "", "10.5555/unfiled")

	citer := func(docID, doi, title, year string) {
		if _, err := DB.Exec(`
			INSERT INTO citing_papers (document_id, citing_doi, title, authors, pub_year, venue)
			VALUES ($1, $2, $3, 'C. Citer', $4, 'ICRA')
			ON CONFLICT (document_id, citing_doi) DO NOTHING`, docID, doi, title, year); err != nil {
			t.Fatalf("seeding citer %q: %v", doi, err)
		}
	}

	// Single-overlap citers: the case the old "2 or more" rule threw away.
	citer(docRobotics, "10.1/only-robotics", "Follow-up on grasping", "2025")
	citer(docVision, "10.1/only-vision", "Follow-up on segmentation", "2025")
	citer(docShared, "10.1/only-shared", "Follow-up on fleets", "2025")
	citer(docUnfiled, "10.1/only-unfiled", "Follow-up on notes", "2025")

	// A citer touching two different collections. It is one discovery for
	// Robotics and a separate one for Vision, and neither may know about the
	// other.
	citer(docRobotics, "10.1/bridges", "Grasping meets segmentation", "2026")
	citer(docVision, "10.1/bridges", "Grasping meets segmentation", "2026")

	// The same citing paper recorded against both Robotics papers with
	// different DOI capitalisation.
	citer(docRobotics, "10.1/MixedCase", "Cased twice", "2024")
	citer(docRobotics2, "10.1/mixedcase", "Cased twice", "2024")

	// A "citer" the user already owns, filed in another collection: it must
	// never be recommended back, whichever collection is being explored.
	citer(docRobotics, "10.5555/VISION", "Already in the library", "2021")

	return func() {
		DB.Exec(`DELETE FROM discovery_insights WHERE user_id IN ($1, $2)`, discOwner, discFriend)
		DB.Exec(`DELETE FROM discovery_feedback WHERE user_id IN ($1, $2)`, discOwner, discFriend)
		DB.Exec(`DELETE FROM documents WHERE user_id IN ($1, $2)`, discOwner, discFriend)
		DB.Exec(`DELETE FROM collections WHERE owner_id IN ($1, $2)`, discOwner, discFriend)
	}
}

const (
	docRobotics  = "aaaaaaaa-0000-0000-0000-000000000001"
	docVision    = "aaaaaaaa-0000-0000-0000-000000000002"
	docShared    = "aaaaaaaa-0000-0000-0000-000000000003"
	docUnfiled   = "aaaaaaaa-0000-0000-0000-000000000004"
	docRobotics2 = "aaaaaaaa-0000-0000-0000-000000000005"
)

func candidatesByDOI(t *testing.T, userID, collection string) map[string]DiscoveryCandidate {
	t.Helper()
	got, err := GetDiscoveryCandidates(userID, collection, DiscoveryQueryOptions{MinOverlap: 1})
	if err != nil {
		t.Fatalf("GetDiscoveryCandidates(%q): %v", collection, err)
	}
	byDOI := make(map[string]DiscoveryCandidate, len(got))
	for _, c := range got {
		byDOI[c.DOI] = c
	}
	return byDOI
}

// TestDiscoveryCoversEveryCollection is the regression test for the reported
// bug: a collection holding cited papers must produce discoveries, whoever
// uploaded them and however few of its papers each citer touches.
func TestDiscoveryCoversEveryCollection(t *testing.T) {
	requireTestDB(t)
	defer seedDiscoveryFixture(t)()

	for _, tc := range []struct{ collection, doi string }{
		{"Robotics", "10.1/only-robotics"},
		{"Vision", "10.1/only-vision"}, // uploaded by a collaborator into an owned collection
		{"Shared", "10.1/only-shared"}, // a collection the owner joined
		{"", "10.1/only-unfiled"},      // no collection at all
	} {
		c, ok := candidatesByDOI(t, discOwner, tc.collection)[tc.doi]
		if !ok {
			t.Errorf("%s is missing from collection %q; a single-overlap citer is still a discovery", tc.doi, tc.collection)
			continue
		}
		if c.Overlap != 1 {
			t.Errorf("%s overlap = %d, want 1", tc.doi, c.Overlap)
		}
		if len(c.Seeds) != 1 {
			t.Errorf("%s seeds = %+v, want exactly one", tc.doi, c.Seeds)
		}
	}
}

// TestDiscoveryNeverLeaksAcrossCollections is the guarantee the whole surface
// is built on. A paper citing both Robotics and Vision is a discovery for each
// of them separately, counted and explained only against the collection being
// explored — never as one paper "bridging" two unrelated reading lists.
func TestDiscoveryNeverLeaksAcrossCollections(t *testing.T) {
	requireTestDB(t)
	defer seedDiscoveryFixture(t)()

	for collection, wantSeed := range map[string]string{
		"Robotics": docRobotics,
		"Vision":   docVision,
	} {
		c, ok := candidatesByDOI(t, discOwner, collection)["10.1/bridges"]
		if !ok {
			t.Errorf("the citer is missing from %q; it cites a paper there", collection)
			continue
		}
		if c.Overlap != 1 {
			t.Errorf("%q overlap = %d, want 1 — only this collection's papers may count", collection, c.Overlap)
		}
		if len(c.Seeds) != 1 || c.Seeds[0].DocID != wantSeed {
			t.Errorf("%q seeds = %+v, want only %s", collection, c.Seeds, wantSeed)
		}
	}

	// And a collection it does not touch never hears about it at all.
	if _, ok := candidatesByDOI(t, discOwner, "Shared")["10.1/bridges"]; ok {
		t.Error("a citer reached a collection none of whose papers it cites")
	}
}

// TestDiscoverySeedsStayAlignedWithinACollection covers the aggregation bug:
// two papers in one collection sharing a title must still be reported as two
// distinct seeds.
func TestDiscoverySeedsStayAlignedWithinACollection(t *testing.T) {
	requireTestDB(t)
	defer seedDiscoveryFixture(t)()

	c, ok := candidatesByDOI(t, discOwner, "Robotics")["10.1/MixedCase"]
	if !ok {
		c, ok = candidatesByDOI(t, discOwner, "Robotics")["10.1/mixedcase"]
	}
	if !ok {
		t.Fatal("the citer of both Robotics papers is missing from discovery")
	}
	if c.Overlap != 2 {
		t.Errorf("overlap = %d, want 2", c.Overlap)
	}
	if len(c.Seeds) != 2 {
		t.Fatalf("seeds = %+v, want two entries despite the shared title", c.Seeds)
	}
	seen := map[string]bool{}
	for _, s := range c.Seeds {
		seen[s.DocID] = true
		if s.Title != "Grasping in Clutter" {
			t.Errorf("seed %s title = %q, want the document's own title", s.DocID, s.Title)
		}
	}
	if !seen[docRobotics] || !seen[docRobotics2] {
		t.Errorf("seed documents = %v, want both Robotics papers", seen)
	}
}

// TestDiscoveryCollapsesDOICaseVariants guards against the same paper appearing
// twice because upstream returned its DOI with different capitalisation.
func TestDiscoveryCollapsesDOICaseVariants(t *testing.T) {
	requireTestDB(t)
	defer seedDiscoveryFixture(t)()

	got, err := GetDiscoveryCandidates(discOwner, "Robotics", DiscoveryQueryOptions{MinOverlap: 1})
	if err != nil {
		t.Fatalf("GetDiscoveryCandidates: %v", err)
	}
	matches := 0
	for _, c := range got {
		if c.DOI == "10.1/MixedCase" || c.DOI == "10.1/mixedcase" {
			matches++
		}
	}
	if matches != 1 {
		t.Errorf("the mixed-case DOI produced %d rows, want 1", matches)
	}
}

// TestDiscoveryExcludesPapersAlreadyOwned keeps the feed to things worth adding.
// Ownership is the one thing read library-wide: a paper filed under Vision is
// not a discovery for Robotics, it is something the user already has.
func TestDiscoveryExcludesPapersAlreadyOwned(t *testing.T) {
	requireTestDB(t)
	defer seedDiscoveryFixture(t)()

	for doi := range candidatesByDOI(t, discOwner, "Robotics") {
		if doi == "10.5555/VISION" {
			t.Error("a paper the user already has in another collection was recommended back to them")
		}
	}
}

// TestDiscoveryCollectionsListing drives the picker, including the collections
// that currently yield nothing — the state the old page could not express.
func TestDiscoveryCollectionsListing(t *testing.T) {
	requireTestDB(t)
	defer seedDiscoveryFixture(t)()

	cols, err := GetDiscoveryCollections(discOwner)
	if err != nil {
		t.Fatalf("GetDiscoveryCollections: %v", err)
	}
	byName := map[string]DiscoveryCollection{}
	for _, c := range cols {
		byName[c.Name] = c
	}
	for name, wantDocs := range map[string]int{"Robotics": 2, "Vision": 1, "Shared": 1, "": 1} {
		c, ok := byName[name]
		if !ok {
			t.Errorf("collection %q is missing from the listing", name)
			continue
		}
		if c.Documents != wantDocs {
			t.Errorf("collection %q holds %d documents, want %d", name, c.Documents, wantDocs)
		}
		if c.WithCitations == 0 {
			t.Errorf("collection %q reports no documents with citation data", name)
		}
		if c.Candidates == 0 {
			t.Errorf("collection %q reports no citing papers", name)
		}
		if c.UpdatedAt.IsZero() {
			t.Errorf("collection %q reports no last-updated time", name)
		}
	}
}

// Parent discovery follows the same subtree boundary as the library: papers
// filed in a child contribute both to the parent's counts and to its citation
// candidates, even when the parent has no paper filed directly in it.
func TestDiscoveryParentIncludesDescendantPapers(t *testing.T) {
	requireTestDB(t)
	ids := nestTree(t)
	t.Cleanup(func() { DB.Exec(`DELETE FROM discovery_feedback WHERE user_id = $1`, nestOwner) })

	seedNestedDoc(t, "cccccccc-0000-4000-8000-000000000051", "Parent Paper", ids["thesis"])
	seedNestedDoc(t, "cccccccc-0000-4000-8000-000000000052", "Child Paper", ids["related"])
	if _, err := DB.Exec(`
		INSERT INTO citing_papers (document_id, citing_doi, title, pub_year)
		VALUES ($1, '10.1/child-citer', 'A Child Follow-up', '2026')`,
		"cccccccc-0000-4000-8000-000000000052"); err != nil {
		t.Fatalf("seeding child citer: %v", err)
	}

	parent, err := GetDiscoveryCollection(nestOwner, "Thesis")
	if err != nil {
		t.Fatalf("GetDiscoveryCollection(Thesis): %v", err)
	}
	if parent == nil {
		t.Fatal("parent collection missing from discovery listing")
	}
	if parent.Documents != 2 || parent.WithCitations != 1 || parent.Candidates != 1 {
		t.Errorf("parent discovery counts = %+v, want 2 documents, 1 with citations, 1 candidate", *parent)
	}

	candidates := candidatesByDOI(t, nestOwner, "Thesis")
	c, ok := candidates["10.1/child-citer"]
	if !ok {
		t.Fatal("parent discovery omitted a citer of a descendant paper")
	}
	if c.Overlap != 1 || len(c.Seeds) != 1 || c.Seeds[0].DocID != "cccccccc-0000-4000-8000-000000000052" {
		t.Errorf("parent candidate = %+v, want the child paper as its only seed", c)
	}

	docs, err := ListCollectionDocuments(nestOwner, "Thesis")
	if err != nil {
		t.Fatalf("ListCollectionDocuments(Thesis): %v", err)
	}
	if len(docs) != 2 {
		t.Errorf("parent ranking prompt has %d documents, want 2 including the child", len(docs))
	}

	if err := SetDiscoveryFeedback(nestOwner, "Thesis", "10.1/child-citer", "A Child Follow-up", DiscoveryHidden); err != nil {
		t.Fatalf("hiding parent candidate: %v", err)
	}
	if _, ok := candidatesByDOI(t, nestOwner, "Thesis")["10.1/child-citer"]; ok {
		t.Error("a candidate hidden from the parent still appears in the parent feed")
	}
}

// TestDiscoveryFeedbackRemovesAPaperFromOneCollectionOnly is the guarantee
// behind hiding: a verdict is an answer about a paper *here*. The citer that
// touches both Robotics and Vision must be able to be noise in one and a
// recommendation in the other.
func TestDiscoveryFeedbackRemovesAPaperFromOneCollectionOnly(t *testing.T) {
	requireTestDB(t)
	defer seedDiscoveryFixture(t)()

	if err := SetDiscoveryFeedback(discOwner, "Robotics", "10.1/BRIDGES", "Grasping meets segmentation", DiscoveryHidden); err != nil {
		t.Fatalf("SetDiscoveryFeedback: %v", err)
	}

	// Stored lower-cased and matched that way, so the case a citer was
	// recorded in cannot decide whether hiding it works.
	if _, ok := candidatesByDOI(t, discOwner, "Robotics")["10.1/bridges"]; ok {
		t.Error("a hidden paper is still in the collection's feed")
	}
	if _, ok := candidatesByDOI(t, discOwner, "Vision")["10.1/bridges"]; !ok {
		t.Error("hiding a paper in one collection removed it from another")
	}

	// The picker's count has to agree with the feed, or a collection promises
	// rows it will not show.
	cols := collectionsByName(t, discOwner)
	if got, want := cols["Robotics"].Candidates, 2; got != want {
		t.Errorf("Robotics candidates = %d, want %d with one paper hidden", got, want)
	}
	if got, want := cols["Vision"].Candidates, 2; got != want {
		t.Errorf("Vision candidates = %d, want %d — untouched", got, want)
	}
	// Hiding every citer of a document must not read as "we have not looked
	// this document up yet": that would tell the reader to wait for data that
	// is already in.
	if cols["Robotics"].WithCitations == 0 {
		t.Error("Robotics reports no looked-up documents after a paper was hidden")
	}

	// Undo puts it back.
	undone, err := ClearDiscoveryFeedback(discOwner, "Robotics", "10.1/bridges")
	if err != nil || !undone {
		t.Fatalf("ClearDiscoveryFeedback = (%v, %v), want (true, nil)", undone, err)
	}
	if _, ok := candidatesByDOI(t, discOwner, "Robotics")["10.1/bridges"]; !ok {
		t.Error("undoing a hide did not return the paper to the feed")
	}
	if again, _ := ClearDiscoveryFeedback(discOwner, "Robotics", "10.1/bridges"); again {
		t.Error("clearing a verdict that was already gone reported a deletion")
	}
}

// TestDiscoveryFeedbackListingKeepsTheTitle covers the undo list: it has to
// name papers that have since left the candidate set entirely, so the title is
// copied at the moment of the verdict and never overwritten with nothing.
func TestDiscoveryFeedbackListingKeepsTheTitle(t *testing.T) {
	requireTestDB(t)
	defer seedDiscoveryFixture(t)()

	if err := SetDiscoveryFeedback(discOwner, "Robotics", "10.1/only-robotics", "Follow-up on grasping", DiscoverySaved); err != nil {
		t.Fatalf("SetDiscoveryFeedback: %v", err)
	}
	// A later verdict on the same paper changes the state and keeps the title.
	if err := SetDiscoveryFeedback(discOwner, "Robotics", "10.1/only-robotics", "", DiscoveryHidden); err != nil {
		t.Fatalf("re-recording a verdict: %v", err)
	}

	items, err := ListDiscoveryFeedback(discOwner, "Robotics")
	if err != nil {
		t.Fatalf("ListDiscoveryFeedback: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("handled list = %+v, want exactly one row", items)
	}
	if items[0].State != DiscoveryHidden {
		t.Errorf("state = %q, want the newer verdict %q", items[0].State, DiscoveryHidden)
	}
	if items[0].Title != "Follow-up on grasping" {
		t.Errorf("title = %q, want the one recorded with the first verdict", items[0].Title)
	}

	if n, err := CountDiscoveryFeedback(discOwner, "Robotics"); err != nil || n != 1 {
		t.Errorf("CountDiscoveryFeedback = (%d, %v), want (1, nil)", n, err)
	}
	if n, _ := CountDiscoveryFeedback(discOwner, "Vision"); n != 0 {
		t.Errorf("Vision counts %d handled papers, want 0", n)
	}
}

// TestGetDiscoveryCollectionMatchesTheListing keeps the single-collection
// lookup — which is what a feed request pays for — honest against the picker's
// listing, including for the unfiled bucket and for a collection that is not
// the user's.
func TestGetDiscoveryCollectionMatchesTheListing(t *testing.T) {
	requireTestDB(t)
	defer seedDiscoveryFixture(t)()

	listed := collectionsByName(t, discOwner)
	for _, name := range []string{"Robotics", "Vision", "Shared", ""} {
		one, err := GetDiscoveryCollection(discOwner, name)
		if err != nil {
			t.Fatalf("GetDiscoveryCollection(%q): %v", name, err)
		}
		if one == nil {
			t.Errorf("GetDiscoveryCollection(%q) = nil, want the same row the listing has", name)
			continue
		}
		want := listed[name]
		if one.Documents != want.Documents || one.WithCitations != want.WithCitations || one.Candidates != want.Candidates {
			t.Errorf("GetDiscoveryCollection(%q) = %+v, want %+v", name, *one, want)
		}
	}

	if one, err := GetDiscoveryCollection(discOwner, "Nowhere"); err != nil || one != nil {
		t.Errorf("GetDiscoveryCollection on a collection the user has no document in = (%v, %v), want (nil, nil)", one, err)
	}
}

// TestListCollectionDocumentsSeesJoinedCollections is the profile bug: the
// ranking prompt is built from these rows, and building it from the user's own
// uploads described a collection they had merely joined as empty.
func TestListCollectionDocumentsSeesJoinedCollections(t *testing.T) {
	requireTestDB(t)
	defer seedDiscoveryFixture(t)()

	docs, err := ListCollectionDocuments(discOwner, "Shared")
	if err != nil {
		t.Fatalf("ListCollectionDocuments: %v", err)
	}
	if len(docs) != 1 || docs[0].Title != "Fleet Coordination" {
		t.Errorf("Shared holds %+v, want the one paper a collaborator uploaded", docs)
	}

	// And a collection is only ever described by its own papers.
	robotics, err := ListCollectionDocuments(discOwner, "Robotics")
	if err != nil {
		t.Fatalf("ListCollectionDocuments(Robotics): %v", err)
	}
	if len(robotics) != 2 {
		t.Errorf("Robotics holds %d papers, want 2", len(robotics))
	}
}

func collectionsByName(t *testing.T, userID string) map[string]DiscoveryCollection {
	t.Helper()
	cols, err := GetDiscoveryCollections(userID)
	if err != nil {
		t.Fatalf("GetDiscoveryCollections: %v", err)
	}
	byName := make(map[string]DiscoveryCollection, len(cols))
	for _, c := range cols {
		byName[c.Name] = c
	}
	return byName
}

func TestDiscoveryInsightCacheIsPerCollection(t *testing.T) {
	requireTestDB(t)
	defer seedDiscoveryFixture(t)()

	if got, err := GetDiscoveryInsights(discOwner, "Robotics"); err != nil || got != nil {
		t.Fatalf("GetDiscoveryInsights on a cold cache = (%v, %v), want (nil, nil)", got, err)
	}

	robotics, _ := json.Marshal(map[string]any{"window": []string{"10.1/only-robotics"}})
	if err := SaveDiscoveryInsights(discOwner, "Robotics", robotics, "gpt-test"); err != nil {
		t.Fatalf("SaveDiscoveryInsights: %v", err)
	}
	got, err := GetDiscoveryInsights(discOwner, "Robotics")
	if err != nil || got == nil {
		t.Fatalf("GetDiscoveryInsights = (%v, %v), want a cached row", got, err)
	}
	if !sameJSON(got.Payload, robotics) || got.Model != "gpt-test" {
		t.Errorf("cached row = %s / %s, want the payload and model just saved", got.Payload, got.Model)
	}

	// A ranking of one collection says nothing about another — reusing it there
	// would put Robotics' reasoning under Vision's papers.
	if other, _ := GetDiscoveryInsights(discOwner, "Vision"); other != nil {
		t.Errorf("Vision read back Robotics' cached ranking: %+v", other)
	}
	vision, _ := json.Marshal(map[string]any{"window": []string{"10.1/only-vision"}})
	if err := SaveDiscoveryInsights(discOwner, "Vision", vision, "gpt-test"); err != nil {
		t.Fatalf("caching a second collection: %v", err)
	}
	if still, _ := GetDiscoveryInsights(discOwner, "Robotics"); still == nil || !sameJSON(still.Payload, robotics) {
		t.Errorf("Robotics' cached ranking = %+v, want it untouched by Vision's", still)
	}

	// A second save replaces the row rather than failing or duplicating it.
	replaced, _ := json.Marshal(map[string]any{"window": []string{"10.1/bridges"}})
	if err := SaveDiscoveryInsights(discOwner, "Robotics", replaced, "gpt-test"); err != nil {
		t.Fatalf("re-saving insights: %v", err)
	}
	got, _ = GetDiscoveryInsights(discOwner, "Robotics")
	if got == nil || !sameJSON(got.Payload, replaced) {
		t.Errorf("cached payload = %s, want the newer one", got.Payload)
	}
}

// sameJSON compares two payloads by value. The column is jsonb, so what comes
// back is Postgres' normalisation of what went in, not the bytes themselves.
func sameJSON(a, b []byte) bool {
	var av, bv any
	if err := json.Unmarshal(a, &av); err != nil {
		return false
	}
	if err := json.Unmarshal(b, &bv); err != nil {
		return false
	}
	return reflect.DeepEqual(av, bv)
}

// TestDiscoveryFeedbackKeepsWhatTheVerdictWasAbout pins that a verdict carries
// the paper's authors and venue, so the next ranking can learn from it, and
// that only that collection's verdicts are returned as signals.
func TestDiscoveryFeedbackKeepsWhatTheVerdictWasAbout(t *testing.T) {
	requireTestDB(t)
	defer seedDiscoveryFixture(t)()

	if err := SetDiscoveryFeedback(discOwner, "Robotics", "10.1/ONLY-ROBOTICS", "Follow-up on grasping", DiscoverySaved); err != nil {
		t.Fatal(err)
	}
	if err := SetDiscoveryFeedback(discOwner, "Vision", "10.1/only-vision", "", DiscoveryHidden); err != nil {
		t.Fatal(err)
	}
	got, err := GetDiscoveryFeedbackSignals(discOwner, "Robotics", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("got %d signals for Robotics, want 1: %+v", len(got), got)
	}
	if got[0].Authors != "C. Citer" || got[0].Venue != "ICRA" || got[0].State != DiscoverySaved {
		t.Errorf("signal = %+v, want the citer's authors and venue", got[0])
	}
}
