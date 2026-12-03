package user

import (
	"testing"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/discovery"
)

func TestHeldPapersMatchByDOIOrTitle(t *testing.T) {
	h := newHeldPapers([]db.HeldPaper{
		{DOI: "10.48550/arXiv.2601.99999", Title: "Graph-Lint: A Schema-Aware Checker for Multi-Stage Pipelines"},
		{DOI: "", Title: "Cost-Adaptive Scheduling for Shared Batch Clusters"},
		{DOI: "", Title: "Introduction"},
	})
	cases := []struct {
		doi, title string
		want       bool
	}{
		{"10.48550/ARXIV.2601.99999", "", true},                                                // DOI, any case
		{"10.1145/999", "Graph-Lint: a schema-aware checker for multi-stage pipelines.", true}, // publisher DOI, same title
		{"10.1145/111", "Cost-adaptive scheduling for shared batch clusters", true},            // held paper has no DOI yet
		{"10.1145/222", "Introduction", false},                                                 // too short to match on
		{"10.1145/333", "Latency-Bounded Continuous Replication for Edge Stores", false},       // not held
	}
	for _, c := range cases {
		if got := h.holds(c.doi, c.title); got != c.want {
			t.Errorf("holds(%q, %q) = %v, want %v", c.doi, c.title, got, c.want)
		}
	}
	var none *heldPapers
	if none.holds("10.1/x", "Cost-Adaptive Scheduling for Shared Batch Clusters") {
		t.Error("a nil set must hold nothing")
	}
}

func TestDropHeldPicksLeavesCacheIntact(t *testing.T) {
	pick := func(doi, title string) libraryPick {
		return libraryPick{Item: discovery.Item{DiscoveryCandidate: db.DiscoveryCandidate{DOI: doi, Title: title}}}
	}
	cached := []libraryPick{
		pick("10.1/a", "Graph Lint A Schema Aware Checker"),
		pick("10.1/b", "Latency Bounded Continuous Replication"),
	}
	h := newHeldPapers([]db.HeldPaper{{Title: "Graph-Lint: a schema-aware checker"}})
	got := dropHeldPicks(h, cached)
	if len(got) != 1 || got[0].DOI != "10.1/b" {
		t.Fatalf("got %+v", got)
	}
	if cached[0].DOI != "10.1/a" || cached[1].DOI != "10.1/b" {
		t.Fatalf("cached strip was modified: %+v", cached)
	}
}
