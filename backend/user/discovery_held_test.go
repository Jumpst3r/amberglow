package user

import (
	"testing"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/discovery"
)

func TestHeldPapersMatchByDOIOrTitle(t *testing.T) {
	h := newHeldPapers([]db.HeldPaper{
		{DOI: "10.48550/arXiv.2601.00001", Title: "Agent-ZTA: A Chain-Aware Zero Trust Model for Multi-Agent Delegation"},
		{DOI: "", Title: "Risk-Adaptive Authorization for Agentic AI Systems"},
		{DOI: "", Title: "Introduction"},
	})
	cases := []struct {
		doi, title string
		want       bool
	}{
		{"10.48550/ARXIV.2601.00001", "", true},                                                           // DOI, any case
		{"10.1145/999", "Agent-ZTA: a chain-aware zero trust model for multi-agent delegation.", true},    // publisher DOI, same title
		{"10.1145/111", "Risk-adaptive authorization for agentic AI systems", true},                       // held paper has no DOI yet
		{"10.1145/222", "Introduction", false},                                                            // too short to match on
		{"10.1145/333", "Assurance-Conditioned Continuous Authorization for Autonomous AI Agents", false}, // not held
	}
	for _, c := range cases {
		if got := h.holds(c.doi, c.title); got != c.want {
			t.Errorf("holds(%q, %q) = %v, want %v", c.doi, c.title, got, c.want)
		}
	}
	var none *heldPapers
	if none.holds("10.1/x", "Risk-Adaptive Authorization for Agentic AI Systems") {
		t.Error("a nil set must hold nothing")
	}
}

func TestDropHeldPicksLeavesCacheIntact(t *testing.T) {
	pick := func(doi, title string) libraryPick {
		return libraryPick{Item: discovery.Item{DiscoveryCandidate: db.DiscoveryCandidate{DOI: doi, Title: title}}}
	}
	cached := []libraryPick{
		pick("10.1/a", "Agent ZTA A Chain Aware Zero Trust Model"),
		pick("10.1/b", "Assurance Conditioned Continuous Authorization"),
	}
	h := newHeldPapers([]db.HeldPaper{{Title: "Agent-ZTA: a chain-aware zero trust model"}})
	got := dropHeldPicks(h, cached)
	if len(got) != 1 || got[0].DOI != "10.1/b" {
		t.Fatalf("got %+v", got)
	}
	if cached[0].DOI != "10.1/a" || cached[1].DOI != "10.1/b" {
		t.Fatalf("cached strip was modified: %+v", cached)
	}
}
