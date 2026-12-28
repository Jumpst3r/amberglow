package db

import (
	"errors"
	"reflect"
	"sort"
	"testing"
)

func cleanExclusions(t *testing.T) {
	t.Helper()
	clean := func() {
		for _, u := range []string{nestOwner, nestReader} {
			DB.Exec(`DELETE FROM discovery_excluded_collections WHERE user_id = $1`, u)
			DB.Exec(`DELETE FROM discovery_ranking_queue WHERE user_id = $1`, u)
		}
	}
	clean()
	t.Cleanup(clean)
}

func shownCollections(t *testing.T, userID string) []string {
	t.Helper()
	cols, err := GetDiscoveryCollections(userID)
	if err != nil {
		t.Fatalf("GetDiscoveryCollections: %v", err)
	}
	out := []string{}
	for _, c := range cols {
		out = append(out, c.Name)
	}
	sort.Strings(out)
	return out
}

func wantShown(t *testing.T, userID string, want ...string) {
	t.Helper()
	// Order is the database's collation, which is not what this is about.
	sort.Strings(want)
	if got := shownCollections(t, userID); len(got)+len(want) > 0 && !reflect.DeepEqual(got, want) {
		t.Errorf("in discovery: %q, want %q", got, want)
	}
}

func setExcluded(t *testing.T, userID, collection string, on bool) DiscoveryExclusions {
	t.Helper()
	got, err := SetDiscoveryExcluded(userID, collection, on)
	if err != nil {
		t.Fatalf("SetDiscoveryExcluded(%q, %v): %v", collection, on, err)
	}
	return got
}

// Taking a collection out covers what is nested in it, and neither its parent
// nor a neighbour whose name starts the same.
func TestDiscoveryExclusionCoversTheSubtreeOnly(t *testing.T) {
	requireTestDB(t)
	ids := nestTree(t)
	cleanExclusions(t)
	near, err := CreateCollectionUnder(nestOwner, "Related Work 2", ptr(ids["thesis"]))
	if err != nil {
		t.Fatal(err)
	}
	seedNestedDoc(t, "cccccccc-0000-4000-8000-000000000061", "Seminal", ids["seminal"])
	seedNestedDoc(t, "cccccccc-0000-4000-8000-000000000062", "Near", near.ID)

	for _, c := range []string{"Thesis", "Thesis/Related Work", "Thesis/Related Work/Seminal", "Thesis/Related Work 2"} {
		if err := EnqueueDiscoveryRanking(nestOwner, c, "weekly", false); err != nil {
			t.Fatal(err)
		}
	}
	if got := setExcluded(t, nestOwner, "Thesis/Related Work", true); !reflect.DeepEqual(got, DiscoveryExclusions{"Thesis/Related Work"}) {
		t.Errorf("exclusions = %q", got)
	}
	wantShown(t, nestOwner, "Thesis", "Thesis/Related Work 2")
	queued, err := ListQueuedDiscoveryRankings(nestOwner)
	if err != nil || !reflect.DeepEqual(queued, map[string]bool{"Thesis": true, "Thesis/Related Work 2": true}) {
		t.Errorf("still queued: %v (err %v)", queued, err)
	}
	// Saying it twice is saying it once.
	setExcluded(t, nestOwner, "Thesis/Related Work", true)
	if got := setExcluded(t, nestOwner, "Thesis/Related Work", false); len(got) != 0 {
		t.Errorf("exclusions after putting it back = %q", got)
	}
	wantShown(t, nestOwner, "Thesis", "Thesis/Related Work", "Thesis/Related Work/Seminal", "Thesis/Related Work 2")

	for _, c := range []string{"", "Nowhere"} {
		if _, err := SetDiscoveryExcluded(nestOwner, c, true); !errors.Is(err, ErrCollectionNotFound) {
			t.Errorf("excluding %q: %v, want ErrCollectionNotFound", c, err)
		}
	}
}

// The choice belongs to the collection, not its name: it survives a rename,
// and deleting the collection leaves the ones nested in it out.
func TestDiscoveryExclusionFollowsTheCollection(t *testing.T) {
	requireTestDB(t)
	ids := nestTree(t)
	cleanExclusions(t)
	setExcluded(t, nestOwner, "Thesis/Related Work", true)

	if err := RenameCollection(ids["related"], nestOwner, "Background"); err != nil {
		t.Fatal(err)
	}
	if got, err := GetDiscoveryExclusions(nestOwner); err != nil || !reflect.DeepEqual(got, DiscoveryExclusions{"Thesis/Background"}) {
		t.Errorf("after a rename: %q (err %v)", got, err)
	}
	if err := DeleteCollection(ids["related"], nestOwner); err != nil {
		t.Fatal(err)
	}
	if got, err := GetDiscoveryExclusions(nestOwner); err != nil || !reflect.DeepEqual(got, DiscoveryExclusions{"Thesis/Seminal"}) {
		t.Errorf("after deleting it: %q (err %v)", got, err)
	}
}

// Someone a collection is shared with chooses for themselves, and the choice
// ends with the share.
func TestDiscoveryExclusionOfASharedCollection(t *testing.T) {
	requireTestDB(t)
	ids := nestTree(t)
	cleanExclusions(t)
	seedNestedDoc(t, "cccccccc-0000-4000-8000-000000000063", "Seminal", ids["seminal"])
	if _, err := DB.Exec(`INSERT INTO collection_members (collection_id, user_id, permission) VALUES ($1, $2, 'read')`,
		ids["related"], nestReader); err != nil {
		t.Fatal(err)
	}
	setExcluded(t, nestReader, "Thesis/Related Work/Seminal", true)
	wantShown(t, nestReader, "Thesis", "Thesis/Related Work")
	wantShown(t, nestOwner, "Thesis", "Thesis/Related Work", "Thesis/Related Work/Seminal")

	// The collection above the shared one is part of the path discovery shows.
	setExcluded(t, nestReader, "Thesis", true)
	wantShown(t, nestReader)

	if _, err := DB.Exec(`DELETE FROM collection_members WHERE user_id = $1`, nestReader); err != nil {
		t.Fatal(err)
	}
	if got, err := GetDiscoveryExclusions(nestReader); err != nil || len(got) != 0 {
		t.Errorf("after the share ended: %q (err %v)", got, err)
	}
	if _, err := SetDiscoveryExcluded(nestReader, "Thesis", true); !errors.Is(err, ErrCollectionNotFound) {
		t.Errorf("excluding someone else's collection: %v, want ErrCollectionNotFound", err)
	}
}
