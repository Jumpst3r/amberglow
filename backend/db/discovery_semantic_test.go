package db

import (
	"testing"
)

// TestDiscoveryEmbeddingsRoundTrip pins the candidate vector cache: vectors
// survive the trip, a vector made by another model reads as missing (and is
// replaced when re-embedded), and DOIs are matched case-insensitively.
func TestDiscoveryEmbeddingsRoundTrip(t *testing.T) {
	requireTestDB(t)
	defer DB.Exec(`DELETE FROM discovery_embeddings WHERE doi LIKE '10.77/%'`)

	if err := SaveDiscoveryEmbeddings(map[string][]float32{"10.77/A": {0.5, -0.25, 1}}, "old-model"); err != nil {
		t.Fatal(err)
	}
	got, err := GetDiscoveryEmbeddings([]string{"10.77/a"}, "old-model")
	if err != nil {
		t.Fatal(err)
	}
	if v := got["10.77/a"]; len(v) != 3 || v[0] != 0.5 || v[1] != -0.25 || v[2] != 1 {
		t.Fatalf("round trip = %v", v)
	}
	missing, err := MissingDiscoveryEmbeddings([]string{"10.77/A", "10.77/b"}, "new-model")
	if err != nil {
		t.Fatal(err)
	}
	if len(missing) != 2 {
		t.Fatalf("missing under a new model = %v, want both", missing)
	}
	if err := SaveDiscoveryEmbeddings(map[string][]float32{"10.77/a": {1, 0}}, "new-model"); err != nil {
		t.Fatal(err)
	}
	if old, _ := GetDiscoveryEmbeddings([]string{"10.77/a"}, "old-model"); len(old) != 0 {
		t.Error("the old model's vector is still served")
	}
	if missing, _ := MissingDiscoveryEmbeddings([]string{"10.77/a", "10.77/b"}, "new-model"); len(missing) != 1 || missing[0] != "10.77/b" {
		t.Errorf("missing after re-embedding = %v", missing)
	}
}

// TestCollectionCentresAndSimilarities pins the per-collection storage: new
// centres drop the similarities computed against the old ones, pruning keeps
// only the current candidates, and document vectors go with their document.
func TestCollectionCentresAndSimilarities(t *testing.T) {
	requireTestDB(t)
	defer seedDiscoveryFixture(t)()
	defer DB.Exec(`DELETE FROM discovery_collection_centres WHERE user_id = $1`, discOwner)
	defer DB.Exec(`DELETE FROM discovery_similarity WHERE user_id = $1`, discOwner)

	docs, err := ListCollectionVectorDocuments(discOwner, "Robotics")
	if err != nil || len(docs) != 2 {
		t.Fatalf("robotics documents = %v, %v", docs, err)
	}
	dv := DocumentVector{Model: "m", Source: DocVectorAbstract, ContentHash: "h1", Vector: []float32{1, 0}}
	if err := SaveDocumentEmbedding(docRobotics, dv); err != nil {
		t.Fatal(err)
	}
	if err := SaveDocumentEmbedding("00000000-0000-0000-0000-00000000dead", dv); err != nil {
		t.Errorf("a deleted document failed the save: %v", err)
	}
	stored, err := GetDocumentEmbeddings([]string{docRobotics, docRobotics2})
	if err != nil || len(stored) != 1 || stored[docRobotics].ContentHash != "h1" {
		t.Fatalf("document vectors = %+v, %v", stored, err)
	}

	cc := CollectionCentres{Model: "m", Centres: [][]float32{{1, 0}, {0, 1}}, Documents: 2, Fingerprint: "fp"}
	if err := SaveCollectionCentres(discOwner, "Robotics", cc); err != nil {
		t.Fatal(err)
	}
	if err := SaveDiscoverySimilarities(discOwner, "Robotics", map[string]float64{"10.1/A": 0.5, "10.1/b": 0.25}); err != nil {
		t.Fatal(err)
	}
	got, err := GetCollectionCentres(discOwner, "Robotics")
	if err != nil || got == nil || len(got.Centres) != 2 || got.Centres[1][1] != 1 || got.Fingerprint != "fp" {
		t.Fatalf("centres = %+v, %v", got, err)
	}
	if err := PruneDiscoverySimilarities(discOwner, "Robotics", []string{"10.1/a"}); err != nil {
		t.Fatal(err)
	}
	sims, _ := GetDiscoverySimilarities(discOwner, "Robotics")
	if len(sims) != 1 || sims["10.1/a"] != 0.5 {
		t.Errorf("after pruning = %v", sims)
	}
	if err := SaveCollectionCentres(discOwner, "Robotics", cc); err != nil {
		t.Fatal(err)
	}
	if sims, _ := GetDiscoverySimilarities(discOwner, "Robotics"); len(sims) != 0 {
		t.Errorf("similarities survived new centres: %v", sims)
	}
	if none, _ := GetCollectionCentres(discOwner, "Vision"); none != nil {
		t.Errorf("Vision has centres: %+v", none)
	}

	if _, err := DB.Exec(`DELETE FROM documents WHERE id = $1`, docRobotics); err != nil {
		t.Fatal(err)
	}
	if left, _ := GetDocumentEmbeddings([]string{docRobotics}); len(left) != 0 {
		t.Error("a deleted document's vector survived")
	}
}
