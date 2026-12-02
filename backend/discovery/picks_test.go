package discovery

import (
	"testing"

	"github.com/Jumpst3r/amberglow/backend/db"
)

func picksFeed() []Item {
	return Rank([]db.DiscoveryCandidate{
		candidate("10.1/a", 5, "2026"),
		candidate("10.1/b", 4, "2025"),
		candidate("10.1/c", 3, "2025"),
		candidate("10.1/d", 2, "2024"),
		candidate("10.1/e", 1, "2020"),
	}, Options{Now: testNow})
}

func strongPicks(dois ...string) *Ranking {
	r := &Ranking{Picks: map[string]Pick{}}
	for _, d := range dois {
		r.Picks[d] = Pick{Relevance: 90, Reason: "Directly on topic."}
	}
	return r
}

func dois(items []Item) []string {
	out := make([]string, len(items))
	for i, it := range items {
		out[i] = it.DOI
	}
	return out
}

// A first ranking announces its best picks, but never more than the cap.
func TestNewTopPicksFirstRankingIsCapped(t *testing.T) {
	got := NewTopPicks(picksFeed(), nil, strongPicks("10.1/a", "10.1/b", "10.1/c", "10.1/d"), nil)
	if len(got) != MaxNotifiedPicks {
		t.Fatalf("got %v, want %d picks", dois(got), MaxNotifiedPicks)
	}
}

// Papers the previous ranking already picked, or that were already announced,
// are not news.
func TestNewTopPicksSkipsKnownPapers(t *testing.T) {
	prev := strongPicks("10.1/a")
	got := NewTopPicks(picksFeed(), prev, strongPicks("10.1/a", "10.1/b", "10.1/c"), map[string]bool{"10.1/b": true})
	if len(got) != 1 || got[0].DOI != "10.1/c" {
		t.Fatalf("got %v, want only 10.1/c", dois(got))
	}
}

// A lukewarm pick is not worth interrupting anyone for.
func TestNewTopPicksNeedsHighRelevance(t *testing.T) {
	next := &Ranking{Picks: map[string]Pick{"10.1/a": {Relevance: MinNotifiedRelevance - 1, Reason: "Somewhat related."}}}
	if got := NewTopPicks(picksFeed(), nil, next, nil); len(got) != 0 {
		t.Fatalf("got %v, want none", dois(got))
	}
}

func TestNewTopPicksWithNoRanking(t *testing.T) {
	if got := NewTopPicks(picksFeed(), nil, nil, nil); got != nil {
		t.Fatalf("got %v, want nil", dois(got))
	}
}
