package user

import (
	"context"
	"strings"
	"testing"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/discovery"
	"github.com/Jumpst3r/amberglow/backend/openalex"
)

// stubVectors embeds by keyword, so a test can say what a text is about.
func stubVectors(texts []string) [][]float32 {
	out := make([][]float32, len(texts))
	for i, t := range texts {
		switch {
		case strings.Contains(t, "grasp"):
			out[i] = []float32{1, 0, 0}
		case strings.Contains(t, "segment"):
			out[i] = []float32{0, 1, 0}
		default:
			out[i] = []float32{0, 0, 1}
		}
	}
	return out
}

// TestRankingPassFillsSimilarities pins the worker's semantic step with a
// stubbed embedder: documents without abstracts are described by their chunk
// vectors, candidates with abstracts are embedded and scored against the
// collection, candidates without get nothing, and the feed carries the result.
func TestRankingPassFillsSimilarities(t *testing.T) {
	requireTestDB(t)
	defer seedSweepFixture(t)()
	defer db.DB.Exec(`DELETE FROM discovery_abstracts WHERE doi LIKE '10.8/broad-%'`)
	defer db.DB.Exec(`DELETE FROM discovery_embeddings WHERE doi LIKE '10.8/broad-%'`)
	defer db.DB.Exec(`DELETE FROM discovery_similarity WHERE user_id = $1`, sweepUser)
	defer db.DB.Exec(`DELETE FROM discovery_collection_centres WHERE user_id = $1`, sweepUser)

	var embedded int
	semanticEmbed = func(_ context.Context, texts []string) ([][]float32, error) {
		embedded += len(texts)
		return stubVectors(texts), nil
	}
	semanticDocChunks = func(context.Context, string) ([]float32, int, error) {
		return []float32{1, 0, 0}, 4, nil // every Broad paper is about grasping
	}
	defer func() { semanticEmbed, semanticDocChunks = nil, nil }()

	abstracts := map[string]string{
		"10.8/broad-a": "We grasp objects in clutter.",
		"10.8/broad-b": "Learning to grasp.",
		"10.8/broad-c": "A study of weather.",
	}
	var asked []string
	windowAbstractLookup = func(_ context.Context, dois []string) (map[string]openalex.Work, error) {
		asked = append(asked, dois...)
		out := map[string]openalex.Work{}
		for _, d := range dois {
			if a, ok := abstracts[d]; ok {
				out[d] = openalex.Work{Abstract: a}
			}
		}
		return out, nil
	}
	defer func() { windowAbstractLookup = nil }()

	prepareSemantics(db.DiscoveryRankingRequest{UserID: sweepUser, Collection: "Broad", Reason: "weekly"})

	sims, err := db.GetDiscoverySimilarities(sweepUser, "Broad")
	if err != nil {
		t.Fatal(err)
	}
	if sims["10.8/broad-a"] < 0.99 || sims["10.8/broad-b"] < 0.99 {
		t.Errorf("grasping citers not close: %v", sims)
	}
	if s, ok := sims["10.8/broad-c"]; !ok || s > 0.01 {
		t.Errorf("weather citer = %v (known %v)", s, ok)
	}
	if _, ok := sims["10.8/broad-d"]; ok {
		t.Error("a citer with no abstract was scored")
	}
	cc, _ := db.GetCollectionCentres(sweepUser, "Broad")
	if cc == nil || cc.Documents != 3 {
		t.Fatalf("centres = %+v", cc)
	}

	// No text is kept: papers without an abstract are remembered as such,
	// and a second pass has nothing new to embed or fetch.
	var stored int
	db.DB.QueryRow(`SELECT COUNT(*) FROM discovery_abstracts WHERE doi LIKE '10.8/broad-%' AND has_abstract`).Scan(&stored)
	if stored != 3 {
		t.Errorf("%d papers recorded as having an abstract, want 3", stored)
	}
	before, askedBefore := embedded, len(asked)
	prepareSemantics(db.DiscoveryRankingRequest{UserID: sweepUser, Collection: "Broad", Reason: "weekly"})
	if embedded != before || len(asked) != askedBefore {
		t.Errorf("second pass embedded %d and fetched %d more", embedded-before, len(asked)-askedBefore)
	}

	feed, _, err := buildFeed(sweepUser, "Broad")
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range feed {
		want := sims[strings.ToLower(it.DOI)]
		if _, known := sims[strings.ToLower(it.DOI)]; !known {
			want = -1
		}
		if it.Similarity != want {
			t.Errorf("%s similarity %v, want %v", it.DOI, it.Similarity, want)
		}
	}

	// Switched off, the feed carries nothing.
	semanticMode = func() discovery.SemanticMode { return discovery.SemanticOff }
	defer func() { semanticMode = discovery.SemanticModeFromEnv }()
	feed, _, _ = buildFeed(sweepUser, "Broad")
	for _, it := range feed {
		if it.Similarity != -1 {
			t.Errorf("%s has a similarity with the signal off", it.DOI)
		}
	}
}
