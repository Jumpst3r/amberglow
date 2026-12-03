package db

import "testing"

// TestFoundationCandidates pins the foundations lane: a reference two of the
// collection's papers cite is offered, with both as seeds; one cited by a
// single paper is not; one the reader owns, or hid here, is not; and another
// collection's references never count.
func TestFoundationCandidates(t *testing.T) {
	requireTestDB(t)
	defer seedDiscoveryFixture(t)()

	ref := func(docID, doi, title string) {
		t.Helper()
		if _, err := DB.Exec(`INSERT INTO document_citations (document_id, raw_reference, parsed_title, reference_doi)
			VALUES ($1, $2, $2, $3)`, docID, title, doi); err != nil {
			t.Fatal(err)
		}
	}
	ref(docRobotics, "10.8/classic", "A Classic")
	ref(docRobotics2, "10.8/CLASSIC", "A Classic")
	ref(docRobotics, "10.8/once", "Cited Once")
	ref(docRobotics, "10.5555/vision", "Owned already")
	ref(docRobotics2, "10.5555/vision", "Owned already")
	ref(docRobotics, "10.8/hidden", "Hidden")
	ref(docRobotics2, "10.8/hidden", "Hidden")
	ref(docVision, "10.8/classic", "A Classic")
	if err := SetDiscoveryFeedback(discOwner, "Robotics", "10.8/hidden", "Hidden", DiscoveryHidden); err != nil {
		t.Fatal(err)
	}

	got, err := GetFoundationCandidates(discOwner, "Robotics", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("got %d foundations, want 1: %+v", len(got), got)
	}
	f := got[0]
	if f.Title != "A Classic" || f.Overlap != 2 || len(f.Seeds) != 2 || f.Lane != LaneFoundation || f.CitedBy != -1 {
		t.Errorf("foundation = %+v", f)
	}
	if vision, _ := GetFoundationCandidates(discOwner, "Vision", 10); len(vision) != 0 {
		t.Errorf("Vision has one citer of the classic, got %+v", vision)
	}

	counts, err := GetDiscoveryLaneCounts(discOwner)
	if err != nil {
		t.Fatal(err)
	}
	if counts["Robotics"] != 1 || counts["Vision"] != 0 {
		t.Errorf("lane counts = %v, want Robotics 1", counts)
	}
}

// TestLaneItemsReplaceKeepsFirstSighting pins lane storage: a refresh replaces
// the lane, a paper that stays keeps when it was first seen, and owned or
// handled papers never come back as candidates.
func TestLaneItemsReplaceKeepsFirstSighting(t *testing.T) {
	requireTestDB(t)
	defer seedDiscoveryFixture(t)()
	defer DB.Exec(`DELETE FROM discovery_lane_items WHERE user_id = $1`, discOwner)

	seeds := []DiscoverySeed{{DocID: docRobotics, Title: "Grasping in Clutter"}}
	if err := ReplaceLaneItems(discOwner, "Robotics", LaneCoupling, []LaneItem{
		{DOI: "10.9/stays", Title: "Stays", Strength: 4, Seeds: seeds, CitedBy: 12},
		{DOI: "10.9/goes", Title: "Goes", Strength: 3, Seeds: seeds, CitedBy: -1},
		{DOI: "10.5555/VISION", Title: "Owned", Strength: 3, Seeds: seeds, CitedBy: -1},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := DB.Exec(`UPDATE discovery_lane_items SET first_seen_at = '2020-01-01' WHERE user_id = $1`, discOwner); err != nil {
		t.Fatal(err)
	}
	if err := ReplaceLaneItems(discOwner, "Robotics", LaneCoupling, []LaneItem{
		{DOI: "10.9/STAYS", Title: "Stays", Strength: 5, Seeds: seeds, CitedBy: 13},
		{DOI: "10.9/new", Title: "New", Strength: 2, Seeds: seeds, CitedBy: -1},
	}); err != nil {
		t.Fatal(err)
	}
	if err := SetDiscoveryFeedback(discOwner, "Robotics", "10.9/new", "New", DiscoveryHidden); err != nil {
		t.Fatal(err)
	}
	got, err := GetLaneItemCandidates(discOwner, "Robotics")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].DOI != "10.9/stays" {
		t.Fatalf("got %+v, want only 10.9/stays", got)
	}
	c := got[0]
	if c.Strength != 5 || c.CitedBy != 13 || c.Overlap != 1 || c.FirstSeenAt.Year() != 2020 || c.Lane != LaneCoupling {
		t.Errorf("candidate = %+v", c)
	}
	if other, _ := GetLaneItemCandidates(discOwner, "Vision"); len(other) != 0 {
		t.Errorf("Vision sees Robotics' lane: %+v", other)
	}
}

// TestFollowedAuthorWorks pins the follow store: works are stored against a
// follow, a repeat lookup reports only what is new, owned papers are not
// listed, and unfollowing drops the works.
func TestFollowedAuthorWorks(t *testing.T) {
	requireTestDB(t)
	defer seedDiscoveryFixture(t)()
	defer DB.Exec(`DELETE FROM followed_authors WHERE user_id = $1`, discOwner)

	col := "Robotics"
	if err := FollowAuthor(discOwner, "A1", "Ada Lovelace", "Analytical Engines", &col); err != nil {
		t.Fatal(err)
	}
	works := []AuthorWork{
		{AuthorID: "A1", DOI: "10.6/one", Title: "One", PubDate: "2026-10-01", CitedBy: -1},
		{AuthorID: "A1", DOI: "10.5555/robotics", Title: "Already mine", CitedBy: 3},
		{AuthorID: "A2", DOI: "10.6/stranger", Title: "Not followed", CitedBy: -1},
	}
	fresh, err := StoreFollowedAuthorWorks(discOwner, []string{"A1"}, works)
	if err != nil {
		t.Fatal(err)
	}
	if len(fresh) != 2 {
		t.Errorf("first lookup fresh = %+v, want the two A1 works", fresh)
	}
	fresh, _ = StoreFollowedAuthorWorks(discOwner, []string{"A1"}, append(works, AuthorWork{AuthorID: "A1", DOI: "10.6/two", Title: "Two", CitedBy: -1}))
	if len(fresh) != 1 || fresh[0].DOI != "10.6/two" {
		t.Errorf("second lookup fresh = %+v, want only 10.6/two", fresh)
	}
	listed, err := ListFollowedAuthorWorks(discOwner, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(listed) != 2 || listed[0].DOI != "10.6/one" || listed[0].AuthorName != "Ada Lovelace" ||
		listed[0].FollowCollection == nil || *listed[0].FollowCollection != "Robotics" {
		t.Errorf("listed = %+v", listed)
	}
	authors, _ := ListFollowedAuthors(discOwner)
	if len(authors) != 1 || authors[0].CheckedAt == nil {
		t.Errorf("followed = %+v, want A1 checked", authors)
	}
	if ok, err := UnfollowAuthor(discOwner, "A1"); err != nil || !ok {
		t.Fatalf("unfollow: %v %v", ok, err)
	}
	if listed, _ := ListFollowedAuthorWorks(discOwner, 10); len(listed) != 0 {
		t.Errorf("works outlived the follow: %+v", listed)
	}
}
