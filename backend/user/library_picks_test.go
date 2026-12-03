package user

import (
	"testing"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/discovery"
)

func pickItem(doi string, relevance int, reason string) discovery.Item {
	return discovery.Item{
		DiscoveryCandidate: db.DiscoveryCandidate{DOI: doi, Title: doi},
		Reason:             reason,
		LLMRelevance:       relevance,
	}
}

func pickDOIs(ps []libraryPick) []string {
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = p.DOI + "@" + p.Collection
	}
	return out
}

// TestSelectLibraryPicks pins the strip's bar and its spread: only confident,
// explained papers near the top of a feed, the best of each collection before
// a second from any, no paper twice, retired papers left out.
func TestSelectLibraryPicks(t *testing.T) {
	feeds := []pickCandidates{
		{Collection: "Robotics", Items: []discovery.Item{
			pickItem("10.1/a", 95, "Extends your grasping work"),
			pickItem("10.1/b", 92, "Same benchmark"),
			pickItem("10.1/c", 60, "Weak case"), // below the bar
			pickItem("10.1/d", 90, ""),          // no reason
		}},
		{Collection: "Vision", Items: []discovery.Item{
			pickItem("10.1/A", 80, "Duplicate of a, other shelf"), // same DOI, other case
			pickItem("10.1/e", 78, "Uses your dataset"),
		}},
		{Collection: "Empty", Items: []discovery.Item{pickItem("10.1/f", 40, "meh")}},
	}

	got := pickDOIs(selectLibraryPicks(feeds, map[string]bool{}, 3))
	// Vision's best is a paper Robotics already holds (DOIs compare without
	// case), so it is skipped and the strip fills from the rest.
	want := []string{"10.1/a@Robotics", "10.1/b@Robotics", "10.1/e@Vision"}
	for i := range want {
		if i >= len(got) || got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}

	// Retiring a DOI retires it on every shelf.
	retired := map[string]bool{"10.1/a": true}
	got = pickDOIs(selectLibraryPicks(feeds, retired, 2))
	want = []string{"10.1/b@Robotics", "10.1/e@Vision"}
	for i := range want {
		if i >= len(got) || got[i] != want[i] {
			t.Fatalf("retired: got %v, want %v", got, want)
		}
	}

	if got := selectLibraryPicks(feeds, nil, 0); len(got) != 0 {
		t.Errorf("limit 0 returned %v", pickDOIs(got))
	}
}

// TestSelectLibraryPicksWindow: a confident paper below the top of its feed is
// one the reader will meet in passing, not a top pick.
func TestSelectLibraryPicksWindow(t *testing.T) {
	var items []discovery.Item
	for i := 0; i < discovery.TopPickWindow; i++ {
		items = append(items, pickItem("10.2/filler"+string(rune('a'+i)), 10, "x"))
	}
	items = append(items, pickItem("10.2/late", 99, "Great but low in the feed"))
	got := selectLibraryPicks([]pickCandidates{{Collection: "C", Items: items}}, nil, 3)
	if len(got) != 0 {
		t.Errorf("got %v, want none", pickDOIs(got))
	}
}
