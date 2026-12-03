package conversation

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Jumpst3r/amberglow/backend/rag"
)

func src(doc string, idx int) Source {
	return Source{DocID: doc, ChunkIndex: idx, Text: doc}
}

func keys(sources []Source) []string {
	out := make([]string, len(sources))
	for i, s := range sources {
		out[i] = s.DocID + ":" + string(rune('0'+s.ChunkIndex))
	}
	return out
}

// Each compared item gets its share before the whole-question search fills
// the rest, and a passage found by several searches appears once.
func TestMergeWithQuotas(t *testing.T) {
	a := []Source{src("a", 1), src("a", 2), src("a", 3)}
	b := []Source{src("b", 1), src("a", 1), src("b", 2)}
	fill := []Source{src("a", 1), src("c", 1), src("c", 2), src("c", 3)}

	got := mergeWithQuotas([][]Source{a, b}, fill, 2, 6)
	want := []string{"a:1", "b:1", "a:2", "b:2", "c:1", "c:2"}
	if !reflect.DeepEqual(keys(got), want) {
		t.Errorf("merge = %v, want %v", keys(got), want)
	}

	// A side with nothing found leaves its share to the fill.
	got = mergeWithQuotas([][]Source{a, nil}, fill, 2, 4)
	if want := []string{"a:1", "a:2", "c:1", "c:2"}; !reflect.DeepEqual(keys(got), want) {
		t.Errorf("merge with an empty side = %v, want %v", keys(got), want)
	}
}

func TestCapCandidates(t *testing.T) {
	docs := []string{"a", "a", "a", "b", "a", "c", "b"}
	docAt := func(i int) string { return docs[i] }
	if got := capCandidates(len(docs), 4, 0, docAt); !reflect.DeepEqual(got, []int{0, 1, 2, 3}) {
		t.Errorf("no per-paper cap: %v", got)
	}
	if got := capCandidates(len(docs), 10, 2, docAt); !reflect.DeepEqual(got, []int{0, 1, 3, 5, 6}) {
		t.Errorf("per-paper cap 2: %v", got)
	}
	if got := capCandidates(len(docs), 2, 1, docAt); !reflect.DeepEqual(got, []int{0, 3}) {
		t.Errorf("limit and cap: %v", got)
	}
}

func TestWithinFocus(t *testing.T) {
	base := rag.CollectionFilter{IDs: []string{"col"}}
	if _, ok := withinFocus(base, nil); ok {
		t.Error("no focus papers must not narrow")
	}
	f, ok := withinFocus(base, []string{"d1", "d2"})
	if !ok || !reflect.DeepEqual(f.Within, []string{"d1", "d2"}) || !reflect.DeepEqual(f.IDs, []string{"col"}) {
		t.Errorf("focus = %+v, ok %v", f, ok)
	}
	if len(base.Within) != 0 {
		t.Error("the caller's filter must not be modified")
	}
	filtered := rag.CollectionFilter{Within: []string{"d2", "d3"}}
	f, ok = withinFocus(filtered, []string{"d1", "d2"})
	if !ok || !reflect.DeepEqual(f.Within, []string{"d2"}) {
		t.Errorf("focus within a metadata filter must intersect, got %+v", f.Within)
	}
	if _, ok := withinFocus(filtered, []string{"d1"}); ok {
		t.Error("an empty intersection leaves nothing to search")
	}
}

func TestClosestPapersNote(t *testing.T) {
	sources := []Source{
		{DocID: "d1", Description: "Paper *One*", Text: "t"},
		{DocID: "d1", Description: "Paper *One*", Text: "t"},
		{DocID: "d2", FileName: "two.pdf", Text: "t"},
		{DocID: "d3", Description: "Empty", Text: " "},
		{DocID: "d4", Description: "Four", Text: "t"},
		{DocID: "d5", Description: "Five", Text: "t"},
	}
	got := closestPapersNote(sources, 3)
	for _, want := range []string{"Paper \\*One\\*", "two.pdf", "Four"} {
		if !strings.Contains(got, want) {
			t.Errorf("note missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "Five") || strings.Contains(got, "Empty") || strings.Count(got, "Paper") != 1 {
		t.Errorf("note must list distinct papers with text, at most 3:\n%s", got)
	}
	if closestPapersNote(nil, 3) != "" {
		t.Error("no sources, no note")
	}
}

func TestInsufficientEvidenceResponseNamesClosestPapers(t *testing.T) {
	resp := insufficientEvidenceResponse("id", "q", "trace", []Source{{DocID: "d", Description: "Nearby Paper", Text: "t"}})
	if resp.Status != "insufficient_evidence" || !strings.Contains(resp.StructuredAnswer, "Nearby Paper") {
		t.Errorf("response = %+v", resp)
	}
	if bare := insufficientEvidenceResponse("id", "q", "trace", nil); bare.StructuredAnswer != guardedResponse("id", "q", "trace", RequestAllow).StructuredAnswer {
		t.Error("with nothing retrieved the refusal is unchanged")
	}
}

func TestShapeAndEffortByIntent(t *testing.T) {
	lookup := shapeFor(intentLookup)
	if lookup.topK != rerankTopK || lookup.perDoc != maxChunksPerDoc || lookup.candidatePerDoc != 0 {
		t.Errorf("a lookup must keep the standing retrieval shape, got %+v", lookup)
	}
	for _, intent := range []questionIntent{intentSurvey, intentListPapers} {
		s := shapeFor(intent)
		if s.perDoc >= lookup.perDoc || s.candidatePerDoc == 0 || s.topK <= lookup.topK {
			t.Errorf("%s must retrieve for breadth, got %+v", intent, s)
		}
	}
	if effortFor(intentLookup) != answerReasoningEffort || effortFor(intentCompare) != synthesisReasoningEffort {
		t.Error("reasoning effort by intent")
	}
}

func TestAnswerGuidance(t *testing.T) {
	if g := answerGuidance(intentLookup, false); len(g) != 0 {
		t.Errorf("a strong lookup needs no extra guidance, got %d sections", len(g))
	}
	g := answerGuidance(intentListPapers, true)
	joined := strings.Join(g, "\n")
	if !strings.Contains(joined, "Paper list question") || !strings.Contains(joined, "Thin evidence") {
		t.Errorf("guidance = %q", joined)
	}
	msgs, _ := buildAnswerMessages("q", []Source{{DocID: "d", Text: "t"}}, nil, nil, answerHistory{}, g...)
	if !strings.Contains(msgs[0].Content, "## Thin evidence") {
		t.Error("guidance must reach the system prompt")
	}
}

func TestSingleDocQueries(t *testing.T) {
	plan := queryPlan{queries: []string{"q1", "q2"}, compareTargets: []string{"t1", "t2"}}
	if got := singleDocQueries(plan); !reflect.DeepEqual(got, []string{"q1", "q2", "t1", "t2"}) {
		t.Errorf("queries = %q", got)
	}
	if len(plan.queries) != 2 {
		t.Error("the plan's variants must not be modified")
	}
}

// A passage carried over from a turn saved before chunk positions were
// stored has none: it must not pick up some other chunk's neighbors.
func TestNeighborsSkipUnknownChunk(t *testing.T) {
	neighbors := map[string]*rag.NeighborChunk{neighborKey("d", 0): {Text: "chunk zero"}}
	if got := neighborText("d", -1, 1, neighbors); got != "" {
		t.Errorf("unknown position took neighbor text %q", got)
	}
	if got := neighborTextForPrompt("d", -1, 1, neighbors, nil); got != "" {
		t.Errorf("unknown position took prompt neighbor text %q", got)
	}
}

// The search-done callback runs once and returns. It once called itself
// through its own sync.Once, so every question hung at "Searching your
// library" as soon as the search finished.
func TestRetrieveMultiDocReportsSearchedOnce(t *testing.T) {
	hist := answerHistory{Turns: []priorTurn{{Query: "q", Sources: []Source{extSource("10.1/x", "Outside")}}}}
	plan := queryPlan{followUp: followUpReformat}
	calls := 0
	done := make(chan error, 1)
	go func() {
		r, err := retrieveMultiDoc(context.Background(), plan, hist, "user", CollectionScope{}, func() { calls++ })
		if err == nil && !r.reused {
			err = fmt.Errorf("strategy %q: the previous sources should be reused", r.strategy)
		}
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("retrieveMultiDoc deadlocked reporting the search as done")
	}
	if calls != 1 {
		t.Errorf("onSearched called %d times, want 1", calls)
	}
}
