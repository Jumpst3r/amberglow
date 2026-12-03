package discovery

import (
	"strings"
	"testing"

	"github.com/Jumpst3r/amberglow/backend/db"
)

func TestMergeLanesKeepsTheStrongestLane(t *testing.T) {
	cite := candidate("10.1/Both", 1, "2025")
	cite.Lane, cite.Venue, cite.CitedBy = db.LaneCites, "", -1
	coupled := db.DiscoveryCandidate{DOI: "10.1/both", Venue: "ICRA", Lane: db.LaneCoupling, Strength: 6, CitedBy: 40}
	related := db.DiscoveryCandidate{DOI: "10.1/only-related", Title: "R", Lane: db.LaneRelated, Overlap: 1, CitedBy: -1}

	got := MergeLanes([]db.DiscoveryCandidate{coupled, related}, []db.DiscoveryCandidate{cite})
	if len(got) != 2 {
		t.Fatalf("got %d rows, want 2", len(got))
	}
	both := got[0]
	if both.Lane != db.LaneCites {
		t.Errorf("lane = %q, want cites (the stronger lane names the row)", both.Lane)
	}
	if strings.Join(both.Lanes, ",") != "coupling,cites" {
		t.Errorf("lanes = %v", both.Lanes)
	}
	if both.Venue != "ICRA" || both.CitedBy != 40 {
		t.Errorf("gaps not filled from the weaker lane: %+v", both)
	}
	if both.Overlap != 1 {
		t.Errorf("overlap = %d, want the citing lane's own", both.Overlap)
	}
}

func TestLanesScoreByTheirOwnEvidence(t *testing.T) {
	mk := func(doi, lane string, overlap, strength int) db.DiscoveryCandidate {
		c := candidate(doi, overlap, "2025")
		c.Lane, c.Lanes, c.Strength = lane, []string{lane}, strength
		return c
	}
	cite1 := mk("10.1/cite1", db.LaneCites, 1, 1)
	weakCoupling := mk("10.1/coupled2", db.LaneCoupling, 1, 2)
	foundation := mk("10.1/found", db.LaneFoundation, 3, 3)
	foundation.PubYear = "1998"
	multi := mk("10.1/multi", db.LaneRelated, 1, 1)
	multi.Lanes = []string{db.LaneRelated, db.LaneAuthor}

	items := Rank([]db.DiscoveryCandidate{cite1, weakCoupling, foundation, multi}, Options{Now: testNow})
	by := map[string]Item{}
	for _, it := range items {
		by[it.DOI] = it
	}
	if by["10.1/coupled2"].Score >= by["10.1/cite1"].Score {
		t.Error("two shared references outranked a direct citation")
	}
	if by["10.1/found"].Score <= by["10.1/cite1"].Score {
		t.Error("a foundation three collection papers cite was buried by its age")
	}
	if !strings.Contains(strings.Join(by["10.1/found"].Signals, "|"), "Cited by 3 papers in this collection") {
		t.Errorf("foundation signals = %v", by["10.1/found"].Signals)
	}
	if !strings.Contains(strings.Join(by["10.1/multi"].Signals, "|"), "Also by an author you follow") {
		t.Errorf("second lane not explained: %v", by["10.1/multi"].Signals)
	}
	prompt := buildPrompt(Profile{Collection: "Robotics"}, items)
	if !strings.Contains(prompt, "shares 2 references with this collection's papers") ||
		!strings.Contains(prompt, "cited by 3 papers in this collection") {
		t.Error("prompt does not say how each candidate is tied to the collection")
	}
}

func TestSameAuthor(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"Ada Lovelace", "Lovelace, Ada", true},
		{"A. Lovelace", "Ada Lovelace", true},
		{"Lovelace", "Ada Lovelace", true},
		{"Bo Li", "Yan Li", false},
		{"Ada Lovelace", "Ada Byron", false},
		{"", "Ada Lovelace", false},
	}
	for _, c := range cases {
		if got := SameAuthor(c.a, c.b); got != c.want {
			t.Errorf("SameAuthor(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}

func TestAuthorLane(t *testing.T) {
	robotics := "Robotics/Grasping"
	works := []db.FollowedAuthorWork{
		{AuthorWork: db.AuthorWork{DOI: "10.6/ada", Title: "Ada's new paper", CitedBy: -1}, AuthorName: "Ada Lovelace"},
		{AuthorWork: db.AuthorWork{DOI: "10.6/ada", Title: "Ada's new paper", CitedBy: -1}, AuthorName: "Charles Babbage"},
		{AuthorWork: db.AuthorWork{DOI: "10.6/grace", Title: "Grace's", CitedBy: -1}, AuthorName: "Grace Hopper", FollowCollection: &robotics},
		{AuthorWork: db.AuthorWork{DOI: "10.6/alan", Title: "Alan's", CitedBy: -1}, AuthorName: "Alan Turing"},
	}
	papers := []db.CollectionPaper{
		{ID: "d1", Title: "Engines", Authors: "Lovelace, A.; Babbage, C."},
	}
	got := AuthorLane("Robotics", works, papers)
	if len(got) != 2 {
		t.Fatalf("got %+v, want Ada's (co-author match) and Grace's (followed from a sub-collection)", got)
	}
	if got[0].DOI != "10.6/ada" || len(got[0].FollowedAuthors) != 2 || got[0].Overlap != 1 {
		t.Errorf("ada = %+v", got[0])
	}
	if got[1].DOI != "10.6/grace" || got[1].Overlap != 0 || got[1].Lane != db.LaneAuthor {
		t.Errorf("grace = %+v", got[1])
	}
	if len(AuthorLane("Vision", works[2:], nil)) != 0 {
		t.Error("an author followed from Robotics leaked into Vision")
	}
}
