package conversation

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

// Answer now: closing the loop's stop channel while an action runs ends the
// loop at once, keeps what was gathered, and reports the cut action as
// stopped rather than failed.
func TestResearchLoopAnswerNow(t *testing.T) {
	st := newResearchState("q")
	st.add([]Source{{DocID: "d1", Description: "One", Text: "first passage", Score: 0.7}})
	slow := &slowTools{fakeTools: &fakeTools{}, release: make(chan struct{})}
	defer close(slow.release)
	stop := make(chan struct{})
	decider := &scriptedDecider{actions: []researchAction{{Action: actSearchExternal, Query: "outside"}}}
	var steps []agentStep
	loop := researchLoop{
		allowExternal: true, decide: decider.decide, tools: slow, steps: &stepCounter{n: 1}, stop: stop,
		onStep: func(s agentStep) {
			steps = append(steps, s)
			if s.Status == "running" {
				close(stop)
			}
		},
	}
	done := make(chan struct{})
	var stopReason string
	go func() {
		_, stopReason = loop.run(context.Background(), st)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the loop did not stop when asked")
	}
	if stopReason != stopReader {
		t.Errorf("stop = %q, want %q", stopReason, stopReader)
	}
	if len(st.sources) != 1 {
		t.Errorf("the evidence so far must stand: %d sources", len(st.sources))
	}
	if last := steps[len(steps)-1]; last.Status != "skipped" || last.Result != "Stopped to answer now" {
		t.Errorf("cut action reported as %+v", last)
	}
}

// Asked for the answer before research begins, the loop runs no round.
func TestResearchLoopStoppedBeforeStart(t *testing.T) {
	stop := make(chan struct{})
	close(stop)
	decider := &scriptedDecider{actions: []researchAction{{Action: actSearchLibrary, Query: "x"}}}
	loop := researchLoop{decide: decider.decide, tools: &fakeTools{}, stop: stop}
	_, reason := loop.run(context.Background(), newResearchState("q"))
	if reason != stopReader || decider.calls != 0 {
		t.Errorf("stop %q after %d planner calls, want %q after none", reason, decider.calls, stopReader)
	}
}

// read_paper reads what has not been gathered yet.
func TestReadPaperSkipsHeldPassages(t *testing.T) {
	st := newResearchState("q")
	held := Source{DocID: "d1", Description: "One", Text: "held passage", ChunkIndex: 1, Score: 0.9}
	st.add([]Source{held})
	tools := &fakeTools{library: func(_ string, within []string) []Source {
		return []Source{held, {DocID: "d1", Description: "One", Text: "unread passage", ChunkIndex: 5, Score: 0.6}}
	}}
	decider := &scriptedDecider{actions: []researchAction{{Action: actReadPaper, Paper: "P1", Query: "method"}}}
	var result string
	loop := researchLoop{decide: decider.decide, tools: tools, onStep: func(s agentStep) {
		if s.Status == "done" {
			result = s.Result
		}
	}}
	loop.run(context.Background(), st)
	if len(st.sources) != 2 || st.sources[1].ChunkIndex != 5 {
		t.Fatalf("sources = %+v, want the unread passage added", st.sources)
	}
	if result != "Found 1 new passage" {
		t.Errorf("result = %q", result)
	}
}

func TestSeedQueryPrefersKeywords(t *testing.T) {
	plan := queryPlan{searchQuery: "Which of the previously cited papers also work outdoors?", queries: []string{" ", "outdoor 3D scene graphs city scale"}}
	if got := seedQuery(plan); got != "outdoor 3D scene graphs city scale" {
		t.Errorf("seed query = %q", got)
	}
	// The question as asked is never the seed: a failed plan falls back to
	// it as its only "variant", and there is no early search then.
	q := "What later work builds on Kimera?"
	if got := seedQuery(queryPlan{searchQuery: q, queries: []string{q}}); got != "" {
		t.Errorf("seed query from a fallback plan = %q", got)
	}
	if got := seedQuery(queryPlan{searchQuery: "standalone"}); got != "" {
		t.Errorf("seed query without keywords = %q", got)
	}
	run := &researchRun{question: q, tools: &fakeTools{}, steps: &stepCounter{}, onStep: func(agentStep) {}}
	run.startSeed(context.Background(), queryPlan{searchQuery: q, queries: []string{q}})
	if run.seed != nil {
		t.Error("no keyword query: no early OpenAlex search")
	}
}

func TestResearchDecisionRequested(t *testing.T) {
	scoped := CollectionScope{IDs: []string{"c1"}}
	rs := researchSettings{enabled: true, openAlex: true, requested: true}
	// Asked for, research runs on reused passages and looks outside a
	// collection-scoped chat.
	trigger, external := researchDecision(queryPlan{}, retrieval{reused: true}, evidenceStrong, scoped, rs)
	if trigger != triggerRequested || !external {
		t.Errorf("requested: trigger %q external %v", trigger, external)
	}
	// Not where the reader turned OpenAlex off, nor on a degraded rerank.
	rs.openAlex = false
	if _, external := researchDecision(queryPlan{}, retrieval{}, evidenceStrong, scoped, rs); external {
		t.Error("requested research must respect the OpenAlex setting")
	}
	if trigger, _ := researchDecision(queryPlan{}, retrieval{degraded: true}, evidenceStrong, scoped, rs); trigger != "" {
		t.Errorf("degraded: trigger %q", trigger)
	}
	// Unasked, reused passages are still not researched.
	rs.requested = false
	if trigger, _ := researchDecision(queryPlan{research: researchDeepen}, retrieval{reused: true}, evidenceStrong, scoped, rs); trigger != "" {
		t.Errorf("reused, unasked: trigger %q", trigger)
	}
	// And research turned off for the install stays off.
	if trigger, _ := researchDecision(queryPlan{}, retrieval{}, evidenceStrong, scoped, researchSettings{requested: true}); trigger != "" {
		t.Errorf("disabled install: trigger %q", trigger)
	}
}

func TestRelevantFloor(t *testing.T) {
	scores := []float32{0.9, 0.1, 0.8, 0.05, 0.3, 0.1, 0.25, 0.01}
	var ranked []Source
	for i, s := range scores {
		ranked = append(ranked, Source{DocID: "d", ChunkIndex: i, Score: s})
	}
	got := relevantFloor(ranked)
	// The first four stand whatever they score; after them only those at
	// or above the floor.
	want := []int{0, 1, 2, 3, 4, 6}
	if len(got) != len(want) {
		t.Fatalf("kept %d, want %d: %+v", len(got), len(want), got)
	}
	for i, w := range want {
		if got[i].ChunkIndex != w {
			t.Errorf("kept[%d] = chunk %d, want %d", i, got[i].ChunkIndex, w)
		}
	}
}

func TestStripOriginTags(t *testing.T) {
	cases := map[string]string{
		"Hughes, Chang, and Carlone’s Hydra (2022; external) is the closest.": "Hughes, Chang, and Carlone’s Hydra (2022) is the closest.",
		"Functional-SLAM (Hu et al., 2026; external) moves further.":          "Functional-SLAM (Hu et al., 2026) moves further.",
		"MemFrontier (external) is related.":                                  "MemFrontier is related.",
		"Lost & Found (External; 2025) targets this.":                         "Lost & Found (2025) targets this.",
		"Yggdrasil (2026, not in your library) is a format.":                  "Yggdrasil (2026) is a format.",
		"An external memory module (Smith, 2020) is used.":                    "An external memory module (Smith, 2020) is used.",
	}
	for in, want := range cases {
		if got := stripOriginTagsText(in); got != want {
			t.Errorf("stripOriginTagsText(%q) = %q, want %q", in, got, want)
		}
	}
	a := &CitedAnswer{TLDR: "Hydra (2022; external) builds on it.", Parts: []AnswerPart{{Markdown: "See (2024; external).{cite:0}"}}}
	stripOriginTags(a)
	if a.TLDR != "Hydra (2022) builds on it." || a.Parts[0].Markdown != "See (2024).{cite:0}" {
		t.Errorf("stripOriginTags = %+v", a)
	}
}

func TestPriorExternalSources(t *testing.T) {
	ext1, ext2 := extSource("10.1/a", "Outside A"), extSource("10.1/b", "Outside B")
	hist := answerHistory{Turns: []priorTurn{{
		Sources: []Source{{DocID: "d1", Text: "library"}, ext1, ext2, ext1},
		Cited:   []int{0, 1, 3},
	}}}
	got := hist.priorExternalSources()
	if len(got) != 1 || got[0].DocID != ext1.DocID {
		t.Errorf("cited outside papers = %+v, want only Outside A", got)
	}
	// Nothing cited: every outside paper the answer was given.
	hist.Turns[0].Cited = nil
	if got := hist.priorExternalSources(); len(got) != 2 {
		t.Errorf("uncited: %d outside papers, want 2", len(got))
	}
	if got := (answerHistory{}).priorExternalSources(); got != nil {
		t.Errorf("first turn: %+v", got)
	}
}

// The saved trail keeps every step as last reported, in order, but not a
// seed that turned out not to be needed.
func TestResearchRunTrail(t *testing.T) {
	var emitted int
	run := &researchRun{steps: &stepCounter{}}
	run.onStep = run.recording(func(agentStep) { emitted++ })
	run.onStep(agentStep{Step: 2, Label: "b", Status: "running"})
	run.onStep(agentStep{Step: 1, Label: "a", Status: "done"})
	run.onStep(agentStep{Step: 2, Label: "b", Status: "done", Result: "Found 2 new passages"})
	run.onStep(agentStep{Step: 3, Label: "seed", Status: "skipped", Result: "Not needed"})
	trail := run.trail()
	if emitted != 4 {
		t.Errorf("emitted %d, want every report passed on", emitted)
	}
	if len(trail) != 2 || trail[0].Step != 1 || trail[1].Status != "done" || trail[1].Result != "Found 2 new passages" {
		t.Errorf("trail = %+v", trail)
	}
}

func TestAnswerNowRunning(t *testing.T) {
	stop := registerRunning("conv-answer-now", "a@example.com", func() {})
	defer unregisterRunning("conv-answer-now")
	if answerNowRunning("conv-answer-now", "b@example.com") {
		t.Fatal("another account must not end someone's research")
	}
	select {
	case <-stop:
		t.Fatal("stopped by the wrong account")
	default:
	}
	if !answerNowRunning("conv-answer-now", "a@example.com") || !answerNowRunning("conv-answer-now", "a@example.com") {
		t.Fatal("the owner's Answer now, sent twice, must be accepted both times")
	}
	select {
	case <-stop:
	default:
		t.Fatal("Answer now did not close the stop channel")
	}
	if answerNowRunning("no-such-conv", "a@example.com") {
		t.Error("an unknown conversation has nothing to stop")
	}
}

// The previous answer's outside papers are kept outside the cap on papers
// research finds, and a search past the cap says so rather than "Nothing
// relevant found"; a search that only finds papers already held says that.
func TestExternalCapAndCarryOver(t *testing.T) {
	st := newResearchState("q")
	var prior []Source
	for i := range 6 {
		prior = append(prior, extSource(fmt.Sprintf("10.1/prior%d", i), fmt.Sprintf("Prior %d", i)))
	}
	if got := st.carryOver(prior); len(got) != 6 {
		t.Fatalf("carried %d papers, want 6", len(got))
	}
	if st.externalFull() {
		t.Fatal("carried-over papers must not fill the cap")
	}

	_, result, _ := externalObservation(st, fetched{outward: true, sources: prior[:2]})
	if result != "Found only papers already gathered" {
		t.Errorf("re-finding held papers: %q", result)
	}

	var found []Source
	for i := range maxExternalPapers + 2 {
		found = append(found, extSource(fmt.Sprintf("10.1/new%d", i), fmt.Sprintf("New %d", i)))
	}
	obs, result, _ := externalObservation(st, fetched{outward: true, sources: found})
	if !strings.Contains(result, "8 papers outside your library") || !strings.Contains(result, "2 more outside your library") {
		t.Errorf("result past the cap: %q", result)
	}
	if !strings.Contains(obs, "limit of 8 is reached") {
		t.Errorf("planner not told the cap is reached: %q", obs)
	}
	if !st.externalFull() {
		t.Fatal("cap should be full")
	}

	_, result, _ = externalObservation(st, fetched{outward: true, sources: []Source{extSource("10.1/late", "Late")}})
	if result != "Found 1 more outside your library, past the 8 an answer can use" {
		t.Errorf("search once full: %q", result)
	}
	l := researchLoop{allowExternal: true}
	if problem := l.check(st, researchAction{Action: actSearchExternal, Query: "more"}); !strings.Contains(problem, "limit") {
		t.Errorf("search_external once full: %q", problem)
	}
	if !strings.Contains(st.render(3, true, "", "", nil), "limit of 8 papers from outside the library is reached") {
		t.Error("planner prompt does not say the cap is reached")
	}
}
