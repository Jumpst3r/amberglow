package conversation

import (
	"context"
	"strings"
	"testing"

	"github.com/Jumpst3r/amberglow/backend/db"
)

// A previous turn that cited passages from three papers, two from the
// first, and was given one more it did not cite.
func carriedTurn() priorTurn {
	return priorTurn{
		Query: "which papers do X?",
		Sources: []Source{
			{DocID: "p1", Description: "Paper one", Text: "Paper one does X.", ChunkIndex: 3, Authors: "A. One", Version: "2021"},
			{DocID: "p1", Description: "Paper one", Text: "Paper one also does Y.", ChunkIndex: 7},
			{DocID: "p2", Description: "Paper two", Text: "Paper two does X too.", ChunkIndex: 1, Authors: "B. Two", Version: "2022"},
			{DocID: "p3", Description: "Paper three", Text: "Paper three is not cited.", ChunkIndex: 2},
			extSource("10.1/carried", "An outside paper on X"),
		},
		Cited: []int{0, 1, 2, 4},
	}
}

func TestCarriesPriorSourcesKinds(t *testing.T) {
	for k, want := range map[followUpKind]bool{
		followUpReformat: true, followUpDrillDown: true, followUpElaborate: true,
		followUpNewTopic: false, followUpNone: false,
	} {
		if got := carriesPriorSources(k); got != want {
			t.Errorf("%q: carries = %v, want %v", k, got, want)
		}
	}
}

// The carried passages are the cited ones, the first of each paper first,
// within the cap.
func TestCarriedCandidatesOnePerPaperFirst(t *testing.T) {
	got, capped := carriedTurn().carriedCandidates()
	if capped != 0 {
		t.Errorf("capped = %d", capped)
	}
	var texts []string
	for _, s := range got {
		texts = append(texts, s.Text)
	}
	want := []string{"Paper one does X.", "Paper two does X too.", extSource("10.1/carried", "An outside paper on X").Text, "Paper one also does Y."}
	if strings.Join(texts, "|") != strings.Join(want, "|") {
		t.Fatalf("candidates = %q, want %q", texts, want)
	}

	var many priorTurn
	for i := range maxCarriedSources + 5 {
		many.Sources = append(many.Sources, Source{DocID: "d", Text: "passage", ChunkIndex: i})
		many.Cited = append(many.Cited, i)
	}
	if got, capped := many.carriedCandidates(); len(got) != maxCarriedSources || capped != 5 {
		t.Errorf("candidates = %d (%d capped), want the cap %d (5)", len(got), capped, maxCarriedSources)
	}
}

// New retrieval keeps its order and numbering; carried passages it already
// holds are not repeated, and the others are added after it.
func TestMergeCarried(t *testing.T) {
	turn := carriedTurn()
	fresh := []Source{
		{DocID: "p9", Text: "A new paper.", ChunkIndex: 0},
		{DocID: "p1", Text: "Paper one does X.", ChunkIndex: 3, Score: 0.7},
	}
	cands, _ := turn.carriedCandidates()
	missing, present := missingCarried(fresh, cands)
	if present != 1 || len(missing) != 3 {
		t.Fatalf("present = %d, missing = %d, want 1, 3", present, len(missing))
	}
	merged, added, newPapers := mergeCarried(fresh, cands)
	if added != 3 || newPapers != 2 {
		t.Fatalf("added = %d (%d new papers), want 3 (2)", added, newPapers)
	}
	if merged[0].DocID != "p9" || merged[1].Score != 0.7 || len(merged) != 5 {
		t.Fatalf("merged = %+v", merged)
	}
	// The carried paper's header shows its metadata in the answer prompt,
	// from its source when the overview is missing.
	ctxStr := formatSourceBlocksGrouped(merged, nil, nil, true)
	if !strings.Contains(ctxStr, "Title: Paper two\nAuthors: B. Two\nYear: 2022") {
		t.Errorf("carried papers lack their headers:\n%s", ctxStr)
	}
}

// Without a reader no library passage is carried (as with reuse), and an
// outside paper's abstract is; the prompt then says the cited passages are
// there, and the count is on the trace.
func TestWithCarriedSourcesRecordsAndTellsTheAnswer(t *testing.T) {
	var merged []Source
	var hist answerHistory
	attrs := rootAttrs(t, func(ctx context.Context) {
		hist = answerHistory{Turns: []priorTurn{carriedTurn()}, FollowUp: followUpDrillDown}
		merged = withCarriedSources(ctx, &hist, "owner", CollectionScope{}, []Source{{DocID: "p1", Text: "Paper one does X.", ChunkIndex: 3}})
	})
	if len(merged) != 2 || !merged[1].External {
		t.Fatalf("merged = %+v, want the outside paper added", merged)
	}
	// Four cited passages: one already in the context, the outside paper
	// added, and the two other library passages left out, as there is no
	// reader.
	for k, want := range map[string]string{
		"rag.follow_up.carried_candidates":            "4",
		"rag.follow_up.carried_present":               "1",
		"rag.follow_up.carried_sources":               "1",
		"rag.follow_up.carried_papers":                "1",
		"rag.follow_up.carried_filtered":              "2",
		"rag.follow_up.carried_filtered.not_reusable": "2",
		"rag.follow_up.carried_filtered.check_failed": "0",
		"rag.follow_up.carried_capped":                "0",
	} {
		if attrs[k] != want {
			t.Errorf("%s = %q, want %q (attrs %v)", k, attrs[k], want, attrs)
		}
	}
	if !hist.Carried || !strings.Contains(hist.questionSection("put those in a table"), carriedInstruction) {
		t.Error("the answer prompt must say the cited passages are among the sources")
	}

	// A new topic carries nothing.
	hist = answerHistory{Turns: []priorTurn{carriedTurn()}, FollowUp: followUpNewTopic}
	if got := withCarriedSources(context.Background(), &hist, "owner", CollectionScope{}, nil); len(got) != 0 || hist.Carried {
		t.Fatalf("new topic carried %+v", got)
	}
	if strings.Contains(hist.questionSection("q"), carriedInstruction) {
		t.Error("a new topic's prompt must not claim carried passages")
	}
}

// With the database: a follow-up carries the papers the last answer cited
// that the reader can still read, whatever the new search found.
func TestFollowUpCarriesCitedPapers(t *testing.T) {
	requireReuseTestDB(t)
	seedReuseFixture(t)
	ctx := context.Background()
	prev := reusePrev()
	turn := priorTurn{Query: "q", Sources: prev, Cited: []int{0, 1, 2, 3}}
	fresh := []Source{{DocID: reuseDocA, Text: "a", ChunkIndex: 1}}

	hist := answerHistory{Turns: []priorTurn{turn}, FollowUp: followUpDrillDown, Reader: reuseOwner}
	if got := reusedIDs(withCarriedSources(ctx, &hist, reuseOwner, CollectionScope{}, fresh)); got != "A,B,C,ext" {
		t.Errorf("owner: context %q, want every cited paper", got)
	}
	hist = answerHistory{Turns: []priorTurn{turn}, FollowUp: followUpElaborate, Reader: reuseReader}
	if got := reusedIDs(withCarriedSources(ctx, &hist, reuseOwner, CollectionScope{}, fresh)); got != "A,B,ext" {
		t.Errorf("collaborator: context %q, want no unreadable paper", got)
	}
	if _, err := db.DB.Exec(`UPDATE documents SET deleted_at = now() WHERE id = $1`, reuseDocB); err != nil {
		t.Fatal(err)
	}
	hist = answerHistory{Turns: []priorTurn{turn}, FollowUp: followUpDrillDown, Reader: reuseOwner}
	if got := reusedIDs(withCarriedSources(ctx, &hist, reuseOwner, CollectionScope{}, fresh)); got != "A,C,ext" {
		t.Errorf("after trashing B: context %q", got)
	}
}

// A passage is the same passage by chunk, or by text when either side
// lacks the chunk position (a source stored before positions were): the
// cited passage found again by the new search is present, and a different
// passage of a paper already in the context is added.
func TestCarriedPassagesMatchByChunkOrText(t *testing.T) {
	fresh := []Source{
		{DocID: "p1", Text: "Paper one does X.", ChunkIndex: 3},
		{DocID: "p2", Text: "Paper two, another passage.", ChunkIndex: 9},
	}
	carried := []Source{
		{DocID: "p1", Text: "Paper one does X.", ChunkIndex: -1},
		{DocID: "p2", Text: "Paper two does X too.", ChunkIndex: 1},
	}
	missing, present := missingCarried(fresh, carried)
	if present != 1 || len(missing) != 1 || missing[0].ChunkIndex != 1 {
		t.Fatalf("present %d missing %+v", present, missing)
	}
	merged, added, newPapers := mergeCarried(fresh, carried)
	if added != 1 || newPapers != 0 || len(merged) != 3 || merged[2].ChunkIndex != 1 {
		t.Fatalf("added %d new %d merged %+v", added, newPapers, merged)
	}
}

// A reformat reuses the previous answer's passages, so every cited one is
// already in its context: the trace says they are present, not that
// nothing was carried.
func TestReformatCarryCountsPresentPassages(t *testing.T) {
	turn := carriedTurn()
	var hist answerHistory
	attrs := rootAttrs(t, func(ctx context.Context) {
		hist = answerHistory{Turns: []priorTurn{turn}, FollowUp: followUpReformat}
		got := withCarriedSources(ctx, &hist, "owner", CollectionScope{}, turn.Sources)
		if len(got) != len(turn.Sources) {
			t.Errorf("context grew from %d to %d", len(turn.Sources), len(got))
		}
	})
	for k, want := range map[string]string{
		"rag.follow_up.carried_candidates": "4",
		"rag.follow_up.carried_present":    "4",
		"rag.follow_up.carried_sources":    "0",
		"rag.follow_up.carried_filtered":   "0",
	} {
		if attrs[k] != want {
			t.Errorf("%s = %q, want %q", k, attrs[k], want)
		}
	}
	if !hist.Carried {
		t.Error("the cited passages are among the sources")
	}
}

// A reformat is kept to the papers the previous answer presented: the
// reused sources also hold papers it was given but did not use, and a
// passage it cited about another paper stays with that paper's entry.
func TestReformatPromptKeepsToThePresentedPapers(t *testing.T) {
	hist := answerHistory{Turns: []priorTurn{carriedTurn()}, FollowUp: followUpReformat, Standalone: "Put the papers one, two and three in a table."}
	got := hist.questionSection("put those in a table")
	for _, want := range []string{
		"Keep to the papers the previous answer presented as its subjects, even where the resolved question lists others",
		"add a paper only when the question asks for more",
		"backs the other paper's entry",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("reformat prompt lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, followUpInstruction) {
		t.Error("a reformat gets the reformat instruction, not the follow-up one")
	}
	hist.FollowUp = followUpDrillDown
	if strings.Contains(hist.questionSection("q"), "presented as its subjects") {
		t.Error("only a reformat is kept to the presented papers")
	}
}
