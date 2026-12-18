package db

import (
	"strconv"
	"testing"
)

// The SQL spells the collection depth bound as a literal; it must stay the
// bound the rest of the code walks paths with.
func TestDocPathDepthMatchesMaxCollectionDepth(t *testing.T) {
	if docPathDepthSQL != strconv.Itoa(MaxCollectionDepth) {
		t.Errorf("docPathDepthSQL = %s, MaxCollectionDepth = %d", docPathDepthSQL, MaxCollectionDepth)
	}
}

// A paper filed in a second collection belongs to that collection's
// discovery too: its feed, its counts and the map. And a paper with a
// collection membership is never "unfiled", whatever its legacy column says.
func TestDiscoveryUsesEveryCollectionAPaperIsIn(t *testing.T) {
	requireTestDB(t)
	defer seedDiscoveryFixture(t)()

	var reading string
	if err := DB.QueryRow(`INSERT INTO collections (owner_id, name) VALUES ($1, 'Reading') RETURNING id`,
		discOwner).Scan(&reading); err != nil {
		t.Fatalf("creating Reading: %v", err)
	}
	// The Vision paper is filed in Reading second: its first collection,
	// documents.collection, stays Vision.
	fileFixtureDocument(t, docVision, reading)

	// A paper whose legacy column is empty but which is in Robotics.
	const docLegacy = "aaaaaaaa-0000-0000-0000-000000000006"
	var robotics string
	if err := DB.QueryRow(`SELECT id FROM collections WHERE owner_id = $1 AND name = 'Robotics'`, discOwner).Scan(&robotics); err != nil {
		t.Fatalf("finding Robotics: %v", err)
	}
	if _, err := DB.Exec(`
		INSERT INTO documents (id, file_name, description, authors, user_id, user_name, collection, doi, pub_year)
		VALUES ($1, 'legacy.pdf', 'Filed without its column', 'A. Author', $2, 'Test User', '', '10.5555/legacy', '2020')`,
		docLegacy, discOwner); err != nil {
		t.Fatalf("seeding the legacy paper: %v", err)
	}
	fileFixtureDocument(t, docLegacy, robotics)
	if _, err := DB.Exec(`
		INSERT INTO citing_papers (document_id, citing_doi, title, authors, pub_year, venue)
		VALUES ($1, '10.1/cites-legacy', 'Cites the legacy paper', 'C. Citer', '2025', 'ICRA')`, docLegacy); err != nil {
		t.Fatalf("seeding a citer: %v", err)
	}

	// The feed.
	if _, ok := candidatesByDOI(t, discOwner, "Reading")["10.1/only-vision"]; !ok {
		t.Error("a citer of a paper filed second in Reading is missing from Reading's feed")
	}
	if _, ok := candidatesByDOI(t, discOwner, "Vision")["10.1/only-vision"]; !ok {
		t.Error("the paper's first collection lost its citer")
	}
	if _, ok := candidatesByDOI(t, discOwner, "Robotics")["10.1/cites-legacy"]; !ok {
		t.Error("a paper in Robotics by membership alone is missing from Robotics' feed")
	}
	if _, ok := candidatesByDOI(t, discOwner, "")["10.1/cites-legacy"]; ok {
		t.Error("a paper in a collection was treated as unfiled because its legacy column is empty")
	}
	if _, ok := candidatesByDOI(t, discOwner, "")["10.1/only-unfiled"]; !ok {
		t.Error("the paper in no collection at all left the unfiled bucket")
	}

	// The picker's counts.
	cols, err := GetDiscoveryCollections(discOwner)
	if err != nil {
		t.Fatalf("GetDiscoveryCollections: %v", err)
	}
	byName := map[string]DiscoveryCollection{}
	for _, c := range cols {
		byName[c.Name] = c
	}
	if c, ok := byName["Reading"]; !ok || c.Documents != 1 || c.Candidates == 0 {
		t.Errorf("Reading = %+v (listed %v), want one paper and its citers", c, ok)
	}
	if c := byName["Robotics"]; c.Documents != 3 {
		t.Errorf("Robotics holds %d papers, want 3 (two filed first, one by membership)", c.Documents)
	}
	if c := byName[""]; c.Documents != 1 {
		t.Errorf("unfiled holds %d papers, want 1", c.Documents)
	}

	// What the ranking prompt describes the collection with.
	docs, err := ListCollectionDocuments(discOwner, "Reading")
	if err != nil || len(docs) != 1 {
		t.Errorf("ListCollectionDocuments(Reading) = %d docs, %v; want 1", len(docs), err)
	}

	// The map: every collection a paper is in.
	g, err := GetPaperGraph(discOwner, PaperGraphOptions{})
	if err != nil {
		t.Fatalf("GetPaperGraph: %v", err)
	}
	for _, p := range g.Papers {
		if p.ID != docVision {
			continue
		}
		has := map[string]bool{}
		for _, c := range p.Collections {
			has[c] = true
		}
		if !has["Vision"] || !has["Reading"] {
			t.Errorf("the Vision paper's collections = %v, want Vision and Reading", p.Collections)
		}
	}
}
