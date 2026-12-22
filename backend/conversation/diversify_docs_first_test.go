package conversation

import (
	"fmt"
	"testing"
)

func docIDs(sources []Source) []string {
	out := make([]string, len(sources))
	for i, s := range sources {
		out[i] = s.DocID
	}
	return out
}

// listSources is a reranked list on uniformly high scores: paper "a" holds
// the top ten passages, each within the soft delta of the last, and papers
// "b" to "e" each have one good passage ranked below them.
func listSources() []Source {
	var out []Source
	score := float32(0.93)
	for i := 0; i < 10; i++ {
		out = append(out, Source{DocID: "a", ChunkIndex: i, Score: score})
		score -= 0.008
	}
	for _, d := range []string{"b", "c", "d", "e"} {
		out = append(out, Source{DocID: d, Score: score})
		score -= 0.008
	}
	// A paper that only touches on the question.
	out = append(out, Source{DocID: "f", Score: 0.40})
	return out
}

func TestDiversifyTopKChainsOnUniformScores(t *testing.T) {
	// The behaviour diversifyDocsFirst exists for: with perDoc=1 the soft
	// delta lets "a" chain up to the hard cap.
	got := diversifyTopK(listSources(), 6, 1)
	n := 0
	for _, s := range got {
		if s.DocID == "a" {
			n++
		}
	}
	if n != hardMaxPerDoc {
		t.Fatalf("paper a kept %d passages, want %d (got %v)", n, hardMaxPerDoc, docIDs(got))
	}
}

func TestDiversifyDocsFirstGivesEveryRelevantPaperASlot(t *testing.T) {
	got := diversifyDocsFirst(listSources(), 6, 1)
	seen := map[string]int{}
	for _, s := range got {
		seen[s.DocID]++
	}
	for _, d := range []string{"a", "b", "c", "d", "e"} {
		if seen[d] == 0 {
			t.Errorf("paper %s has no slot: %v", d, docIDs(got))
		}
	}
	if seen["f"] != 0 {
		t.Errorf("paper f is outside the band yet took a slot before a second passage of a: %v", docIDs(got))
	}
	if len(got) != 6 || seen["a"] != 2 {
		t.Errorf("got %v, want the five papers plus a's second passage", docIDs(got))
	}
	for i := 1; i < len(got); i++ {
		if got[i].Score > got[i-1].Score {
			t.Fatalf("result is not in rank order: %v", got)
		}
	}
}

func TestDiversifyDocsFirstFillsUnderCaps(t *testing.T) {
	// Room for everything: the band's papers first, then the rest in rank
	// order, "f" included, "a" still bounded by the hard cap.
	got := diversifyDocsFirst(listSources(), 20, 1)
	seen := map[string]int{}
	for _, s := range got {
		seen[s.DocID]++
	}
	if seen["a"] != hardMaxPerDoc || seen["f"] != 1 {
		t.Fatalf("counts %v", seen)
	}
}

func TestDiversifyDocsFirstThresholdFloor(t *testing.T) {
	// Top score on the reranker's scale but low: the floor is the
	// relevance threshold, not top-band.
	sources := []Source{{DocID: "a", Score: 0.25}, {DocID: "a", Score: 0.24}, {DocID: "b", Score: 0.12}}
	got := diversifyDocsFirst(sources, 2, 1)
	if fmt.Sprint(docIDs(got)) != "[a a]" {
		t.Fatalf("got %v, want b (under the threshold) left to the fill pass, where a's next passage outranks it", docIDs(got))
	}
	// Retrieval-order scores (no reranker): only the band applies.
	rrf := []Source{{DocID: "a", Score: 0.033}, {DocID: "a", Score: 0.032}, {DocID: "b", Score: 0.016}}
	if got := diversifyDocsFirst(rrf, 2, 1); fmt.Sprint(docIDs(got)) != "[a b]" {
		t.Fatalf("got %v, want one passage per paper", docIDs(got))
	}
}

func TestDiversifyDocsFirstEdges(t *testing.T) {
	if got := diversifyDocsFirst(nil, 5, 1); len(got) != 0 {
		t.Errorf("nil input gave %v", got)
	}
	if got := diversifyDocsFirst(listSources(), 0, 1); len(got) != 0 {
		t.Errorf("topK 0 gave %v", got)
	}
}

func TestListShapeIsDocsFirstWithMoreHeadroom(t *testing.T) {
	s := shapeFor(intentListPapers)
	if !s.docsFirst || s.topK+s.rerankHeadroom != 60 {
		t.Errorf("list shape %+v: want docsFirst and 60 reranked", s)
	}
	for _, intent := range []questionIntent{intentLookup, intentCompare, intentSurvey} {
		if o := shapeFor(intent); o.docsFirst || o.rerankHeadroom != 0 {
			t.Errorf("%s must keep diversifyTopK and the default headroom, got %+v", intent, o)
		}
	}
}
