package db

import "testing"

// CollectionPathsByID replaces a CollectionPath call per collection on the
// library list, so it has to give exactly the answers CollectionPath gives.
func TestCollectionPathsByIDMatchesCollectionPath(t *testing.T) {
	requireTestDB(t)
	ids := nestTree(t)

	var all []string
	for _, id := range ids {
		all = append(all, id)
	}
	missing := "00000000-0000-0000-0000-00000000abcd"
	got, err := CollectionPathsByID(append(all, missing))
	if err != nil {
		t.Fatalf("CollectionPathsByID: %v", err)
	}
	for key, id := range ids {
		want, err := CollectionPath(id)
		if err != nil {
			t.Fatalf("CollectionPath(%s): %v", key, err)
		}
		if got[id] != want {
			t.Errorf("%s: batched path %q, single path %q", key, got[id], want)
		}
	}
	if got[ids["seminal"]] != "Thesis/Related Work/Seminal" {
		t.Errorf("seminal path = %q", got[ids["seminal"]])
	}
	if _, ok := got[missing]; ok {
		t.Errorf("an unknown id should be absent, got %q", got[missing])
	}
	if empty, err := CollectionPathsByID(nil); err != nil || len(empty) != 0 {
		t.Errorf("no ids: got %v, %v", empty, err)
	}
}

// A document filed into a nested collection lists its full path.
func TestAttachDocumentCollectionsNestedPaths(t *testing.T) {
	requireTestDB(t)
	ids := nestTree(t)
	docID := "44444444-0000-0000-0000-000000000001"
	seedNestedDoc(t, docID, "Paper", ids["seminal"])
	fileFixtureDocument(t, docID, ids["teachingDrafts"])
	docs := []Document{{ID: docID}}
	if err := AttachDocumentCollections(docs); err != nil {
		t.Fatalf("AttachDocumentCollections: %v", err)
	}
	want := map[string]bool{"Thesis/Related Work/Seminal": true, "Teaching/Drafts": true}
	if len(docs[0].Collections) != len(want) {
		t.Fatalf("collections = %v", docs[0].Collections)
	}
	for _, p := range docs[0].Collections {
		if !want[p] {
			t.Errorf("unexpected path %q in %v", p, docs[0].Collections)
		}
	}
}
