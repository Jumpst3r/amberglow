package discovery

import (
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/Jumpst3r/amberglow/backend/db"
)

func feedFixture() []Item {
	return Rank([]db.DiscoveryCandidate{
		candidate("10.1/strong", 4, "2026"),
		candidate("10.1/middle", 2, "2024"),
		candidate("10.1/weak", 1, "2011"),
	}, Options{Now: testNow})
}

// TestApplyPromotesTheModelsPick is the point of the LLM pass: a paper the
// deterministic score buried can be lifted by topical judgement.
func TestApplyPromotesTheModelsPick(t *testing.T) {
	feed := feedFixture()
	if feed[len(feed)-1].DOI != "10.1/weak" {
		t.Fatalf("fixture assumption broken: last item is %q", feed[len(feed)-1].DOI)
	}

	ranked := Apply(feed, &Ranking{
		Picks: map[string]Pick{
			"10.1/weak": {Relevance: 98, Reason: "Extends your indexing work directly."},
		},
	})

	if ranked[0].DOI != "10.1/weak" {
		t.Errorf("feed[0] = %q, want the model's top pick promoted", ranked[0].DOI)
	}
	if ranked[0].Reason == "" {
		t.Errorf("pick lost its reason: %+v", ranked[0])
	}
	if ranked[0].LLMRelevance != 98 {
		t.Errorf("llm relevance = %d, want 98", ranked[0].LLMRelevance)
	}
}

// TestApplyLeavesUnpickedItemsComparable checks the blend does not put picked
// and unpicked items on different scales — the bug that would let a weak pick
// outrank a strong unpicked paper purely through unit mismatch.
func TestApplyLeavesUnpickedItemsComparable(t *testing.T) {
	feed := feedFixture()
	ranked := Apply(feed, &Ranking{Picks: map[string]Pick{
		"10.1/weak": {Relevance: 5, Reason: "Marginal."},
	}})

	for _, it := range ranked {
		if it.Score < 0 || it.Score > 100 {
			t.Errorf("%s scored %v, want a 0-100 blended score", it.DOI, it.Score)
		}
	}
	if ranked[len(ranked)-1].DOI != "10.1/weak" {
		t.Errorf("last item = %q, want the paper the model rated 5 to stay last", ranked[len(ranked)-1].DOI)
	}
}

// TestApplyWithNoRankingIsANoOp is what makes the LLM pass safe to fail.
func TestApplyWithNoRankingIsANoOp(t *testing.T) {
	feed := feedFixture()
	if got := Apply(feed, nil); len(got) != len(feed) || got[0].DOI != feed[0].DOI {
		t.Errorf("Apply(nil) changed the feed: %v", got)
	}
	if got := Apply(feed, &Ranking{}); got[0].DOI != feed[0].DOI {
		t.Errorf("Apply(empty) changed the feed: %v", got)
	}
}

// TestCachedRankingSurvivesPapersLeavingTheFeed is the reuse rule that makes
// hiding and importing cheap. A paper leaving the feed — hidden, imported,
// filed by a collaborator — cannot change the model's verdict on the papers
// that remain, so it must not throw the whole pass away.
func TestCachedRankingSurvivesPapersLeavingTheFeed(t *testing.T) {
	ranking := rankingOver(feedFixture())

	shorter := Rank([]db.DiscoveryCandidate{
		candidate("10.1/strong", 4, "2026"),
		candidate("10.1/weak", 1, "2011"),
	}, Options{Now: testNow})

	if !ranking.Covers(shorter) {
		t.Errorf("coverage = %v, want the cached ranking reused after a paper left", ranking.Coverage(shorter))
	}
	if !ranking.Covers(feedFixture()) {
		t.Error("a ranking does not cover the very feed it was produced from")
	}
	if !ranking.Covers(nil) {
		t.Error("an empty feed has nothing left to judge and must count as covered")
	}
}

// TestCachedRankingIsDroppedWhenNewPapersArrive is the other half: new citing
// data is exactly what the model has not seen, and serving old reasoning over
// it would leave the new papers silently unexplained at the top of the feed.
func TestCachedRankingIsDroppedWhenNewPapersArrive(t *testing.T) {
	ranking := rankingOver(feedFixture())

	arrived := Rank([]db.DiscoveryCandidate{
		candidate("10.1/strong", 4, "2026"),
		candidate("10.1/middle", 2, "2024"),
		candidate("10.1/brand-new", 3, "2026"),
	}, Options{Now: testNow})

	if ranking.Covers(arrived) {
		t.Errorf("coverage = %v, want a fresh pass once a third of the window is unseen", ranking.Coverage(arrived))
	}

	// A payload written before rankings recorded their window, and a missing
	// ranking, both mean "nothing has been judged".
	if (&Ranking{Picks: map[string]Pick{"10.1/strong": {}}}).Covers(feedFixture()) {
		t.Error("a ranking with no recorded window was treated as covering the feed")
	}
	var none *Ranking
	if none.Covers(feedFixture()) {
		t.Error("a missing ranking was treated as covering the feed")
	}
}

// TestCoverageToleratesASmallTurnover pins the slack: on a full window, a
// handful of papers the model never saw is not worth a whole pass, and a
// larger turnover is.
func TestCoverageToleratesASmallTurnover(t *testing.T) {
	full := make([]db.DiscoveryCandidate, 0, rerankWindow)
	for i := 0; i < rerankWindow; i++ {
		full = append(full, candidate("10.1/p"+strconv.Itoa(i), 3, "2025"))
	}
	feed := Rank(full, Options{Now: testNow})
	ranking := rankingOver(feed)

	replace := func(n int) []Item {
		next := make([]db.DiscoveryCandidate, len(full))
		copy(next, full)
		for i := 0; i < n; i++ {
			next[i] = candidate("10.1/new"+strconv.Itoa(i), 3, "2025")
		}
		return Rank(next, Options{Now: testNow})
	}

	if !ranking.Covers(replace(4)) {
		t.Errorf("coverage = %v with 4 of %d papers new, want the cache reused", ranking.Coverage(replace(4)), rerankWindow)
	}
	if ranking.Covers(replace(8)) {
		t.Errorf("coverage = %v with 8 of %d papers new, want a fresh pass", ranking.Coverage(replace(8)), rerankWindow)
	}
}

// rankingOver is a pass that saw exactly the given feed's window.
func rankingOver(items []Item) *Ranking {
	r := &Ranking{Picks: map[string]Pick{}}
	for _, it := range window(items) {
		r.Window = append(r.Window, strings.ToLower(it.DOI))
	}
	return r
}

// TestBuildPromptNumbersCandidates covers the contract the schema relies on:
// the model answers with positions, so the prompt must number every candidate
// and never exceed the rerank window.
func TestBuildPromptNumbersCandidates(t *testing.T) {
	var cands []db.DiscoveryCandidate
	for i := 0; i < rerankWindow+15; i++ {
		cands = append(cands, candidate("10.1/p"+strconv.Itoa(i), 2, "2025"))
	}
	feed := Rank(cands, Options{Now: testNow, Limit: rerankWindow + 15})
	win := window(feed)
	if len(win) != rerankWindow {
		t.Fatalf("window has %d candidates, want %d", len(win), rerankWindow)
	}

	prompt := buildPrompt(Profile{Collection: "Robotics", Field: "Computer Science"}, win)
	if !strings.Contains(prompt, "1. ") || !strings.Contains(prompt, strconv.Itoa(rerankWindow)+". ") {
		t.Error("prompt does not number candidates from 1 to the window size")
	}
	if strings.Contains(prompt, strconv.Itoa(rerankWindow+1)+". ") {
		t.Error("prompt numbers a candidate beyond the window")
	}
	if !strings.Contains(prompt, "Computer Science") {
		t.Error("prompt dropped the researcher's field")
	}
}

// TestBuildPromptIsScopedToOneCollection is the prompt half of the isolation
// guarantee: the model is told which collection it is judging for, and is given
// that collection's papers and nothing else. A neighbouring collection's titles
// in the context would pull its judgement across the line the user drew.
func TestBuildPromptIsScopedToOneCollection(t *testing.T) {
	prompt := buildPrompt(Profile{
		Collection: "Robotics",
		TopTitles:  []string{"Grasping in Clutter"},
	}, feedFixture())

	if !strings.Contains(prompt, "COLLECTION: Robotics") {
		t.Error("prompt does not name the collection it is ranking for")
	}
	if !strings.Contains(prompt, "in this collection") {
		t.Error("prompt does not frame overlap as belonging to this collection")
	}
	if strings.Contains(strings.ToLower(prompt), "their library") {
		t.Error("prompt talks about the whole library; the model is judging one collection")
	}
}

// TestPromptAsksForNoFieldCommentary: the model rates and explains individual
// papers, and is told not to opine on where the field is going.
func TestPromptAsksForNoFieldCommentary(t *testing.T) {
	if !strings.Contains(systemPrompt, "Do not comment on where the field is heading") {
		t.Error("the system prompt no longer forbids general research-direction commentary")
	}
	if strings.Contains(strings.ToLower(string(rankingSchema)), "briefing") {
		t.Error("the response schema still has a briefing field for the model to fill")
	}
}

// TestBuildPromptNamesUnfiledPapers keeps the unfiled bucket legible: an empty
// collection name in the prompt would read as a missing value.
func TestBuildPromptNamesUnfiledPapers(t *testing.T) {
	prompt := buildPrompt(Profile{Collection: ""}, feedFixture())
	if !strings.Contains(prompt, "COLLECTION: Unfiled papers") {
		t.Error("the unfiled bucket reaches the model as a blank name")
	}
}

func TestClipCollapsesWhitespaceAndTruncates(t *testing.T) {
	if got := clip("  a\n\tb   c  ", 100); got != "a b c" {
		t.Errorf("clip = %q, want whitespace collapsed", got)
	}
	long := strings.Repeat("x", 300)
	got := clip(long, 10)
	if len([]rune(got)) != 11 || !strings.HasSuffix(got, "…") {
		t.Errorf("clip truncated to %q, want 10 characters plus an ellipsis", got)
	}
}

// TestBuildPromptCarriesAbstracts pins that the model judges fit from more
// than titles: candidate abstracts and the collection's key papers reach the
// prompt, clipped, and never split a multi-byte character.
func TestBuildPromptCarriesAbstracts(t *testing.T) {
	feed := feedFixture()
	feed[0].Abstract = "We study grasp synthesis for cluttered bins. " + strings.Repeat("é", 400)
	prompt := buildPrompt(Profile{
		Collection: "Robotics",
		KeyPapers:  []ProfilePaper{{Title: "Grasping in Clutter", Abstract: "Bin picking with suction."}},
	}, feed)
	if !strings.Contains(prompt, "abstract: We study grasp synthesis") {
		t.Error("candidate abstract missing from the prompt")
	}
	if !strings.Contains(prompt, "abstract: Bin picking with suction.") {
		t.Error("key paper abstract missing from the prompt")
	}
	if !utf8.ValidString(prompt) {
		t.Error("clipping an abstract produced invalid UTF-8")
	}
	if strings.Count(prompt, "é") >= 400 {
		t.Error("candidate abstract was not clipped")
	}
}

// The model sees how widely each collection paper a candidate cites is cited,
// and is told that citing famous papers is weak evidence.
func TestBuildPromptShowsSeedCitationCounts(t *testing.T) {
	famous := 100000
	it := Item{DiscoveryCandidate: db.DiscoveryCandidate{
		DOI: "10.1/x", Title: "A survey", Lane: db.LaneCites, Overlap: 1,
		Seeds: []db.DiscoverySeed{{DocID: "d1", Title: "A famous classic", Citations: &famous}},
	}, CitationsPerYear: -1}
	prompt := buildPrompt(Profile{Collection: "Classics"}, []Item{it})
	if !strings.Contains(prompt, "A famous classic (cited 100,000 times)") {
		t.Errorf("prompt does not give the seed's citation count:\n%s", prompt)
	}
	if !strings.Contains(systemPrompt, "Citing the collection's most famous papers is weak evidence") {
		t.Error("system prompt lost the line on famous papers")
	}
}
