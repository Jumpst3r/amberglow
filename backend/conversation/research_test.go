package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/llm"
	"github.com/Jumpst3r/amberglow/backend/openalex"
)

// syntheticAbstract is generated filler long enough to pass the abstract
// length bar (fixtures never carry real abstracts).
func syntheticAbstract(topic string) string {
	return strings.Repeat("This synthetic abstract describes "+topic+" for a test. ", 8)
}

func extSource(doi, title string) Source {
	s, ok := externalSource(openalex.Work{DOI: doi, Title: title, Authors: "A. Author; B. Author", PubYear: "2024", Abstract: syntheticAbstract(title)})
	if !ok {
		panic("fixture rejected")
	}
	return s
}

// scriptedDecider returns the given rounds in turn, or else the given
// actions one per round, then "answer".
type scriptedDecider struct {
	rounds  [][]researchAction
	actions []researchAction
	calls   int
	prompts []string
	schemas []string
	err     error
	onCall  func()
}

func (d *scriptedDecider) decide(_ context.Context, msgs []llm.Message, schema json.RawMessage) (string, error) {
	d.calls++
	if d.onCall != nil && d.calls == 1 {
		d.onCall()
	}
	d.prompts = append(d.prompts, msgs[len(msgs)-1].Content)
	d.schemas = append(d.schemas, string(schema))
	if d.err != nil {
		return "", d.err
	}
	round := []researchAction{{Action: actAnswer}}
	switch {
	case len(d.rounds) > 0:
		round, d.rounds = d.rounds[0], d.rounds[1:]
	case len(d.actions) > 0:
		round, d.actions = []researchAction{d.actions[0]}, d.actions[1:]
	}
	b, _ := json.Marshal(map[string]interface{}{"actions": round})
	return string(b), nil
}

type fakeTools struct {
	mu        sync.Mutex
	library   func(query string, within []string) []Source
	external  externalFind
	cites     externalFind
	searches  []string
	withins   [][]string
	citedDOIs []string
}

func (f *fakeTools) searchLibrary(_ context.Context, query string, _ metadataFilter, within []string) ([]Source, error) {
	f.mu.Lock()
	f.searches = append(f.searches, query)
	f.withins = append(f.withins, within)
	f.mu.Unlock()
	if f.library == nil {
		return nil, nil
	}
	return f.library(query, within), nil
}

func (f *fakeTools) readPaper(ctx context.Context, query, docID string, exclude map[string]bool) ([]Source, error) {
	found, err := f.searchLibrary(ctx, query, metadataFilter{}, []string{docID})
	return unread(found, exclude, readPaperPassages), err
}

func (f *fakeTools) searchExternal(context.Context, string, int, int) (externalFind, error) {
	return f.external, nil
}

func (f *fakeTools) citations(_ context.Context, p *researchPaper, _ string) (externalFind, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.citedDOIs = append(f.citedDOIs, p.doi)
	return f.cites, nil
}

func TestResearchLoopGathersFromLibraryAndOutside(t *testing.T) {
	st := newResearchState("How do sparse attention methods scale?")
	st.add([]Source{{DocID: "d1", Description: "Library Paper One", Text: "passage one", ChunkIndex: 3, Score: 0.7}})

	tools := &fakeTools{
		library: func(query string, within []string) []Source {
			if len(within) == 1 && within[0] == "d9" {
				return []Source{{DocID: "d9", Description: "Owned Paper", Text: "owned passage", ChunkIndex: 1, Score: 0.6}}
			}
			if len(within) == 1 && within[0] == "d1" {
				return []Source{{DocID: "d1", Description: "Library Paper One", Text: "deeper passage", ChunkIndex: 7, Score: 0.8}}
			}
			return []Source{
				{DocID: "d1", Description: "Library Paper One", Text: "passage one", ChunkIndex: 3, Score: 0.7},
				{DocID: "d2", Description: "Library Paper Two", Text: "passage two", ChunkIndex: 0, Score: 0.5},
			}
		},
		external: externalFind{sources: []Source{extSource("10.1234/ext.1", "External Paper")}, inLibrary: []string{"d9"}},
	}
	decider := &scriptedDecider{actions: []researchAction{
		{Action: actSearchLibrary, Query: "sparse attention complexity"},
		{Action: actSearchExternal, Query: "sparse attention scaling"},
		{Action: actReadPaper, Paper: "p1", Query: "memory use"},
	}}
	var steps []agentStep
	loop := researchLoop{allowExternal: true, decide: decider.decide, tools: tools, steps: &stepCounter{n: 1}, onStep: func(s agentStep) { steps = append(steps, s) }}

	ran, stop := loop.run(context.Background(), st)
	if ran != 3 || stop != "answer" || decider.calls != 4 {
		t.Fatalf("ran %d, stop %q, planner calls %d; want 3 actions then answer", ran, stop, decider.calls)
	}
	if len(st.sources) != 5 {
		t.Errorf("pool = %d sources, want 5 (passage one once, passage two, the external abstract, the owned paper's and the deeper passage)", len(st.sources))
	}
	if st.external != 1 || !st.byDoc[externalDocID("10.1234/ext.1")].external {
		t.Errorf("the external paper must be held as external: %+v", st.byDoc)
	}
	// A found paper the reader owns is searched in the library, not shown as missing from it.
	if got := tools.withins[1]; len(got) != 1 || got[0] != "d9" || tools.searches[1] != st.question {
		t.Errorf("owned find searched as %q within %v", tools.searches[1], got)
	}

	if len(steps) != 6 {
		t.Fatalf("steps = %+v, want a running and an end event for each of 3 actions", steps)
	}
	for i, s := range steps {
		wantStep, wantStatus := 2+i/2, "running"
		if i%2 == 1 {
			wantStatus = "done"
		}
		if s.Step != wantStep || s.Status != wantStatus || s.Label == "" {
			t.Errorf("step event %d = %+v, want step %d %s", i, s, wantStep, wantStatus)
		}
	}
	if !strings.Contains(steps[2].Label, "OpenAlex") || !strings.Contains(steps[4].Label, "Library Paper One") {
		t.Errorf("labels: %q, %q", steps[2].Label, steps[4].Label)
	}

	last := decider.prompts[len(decider.prompts)-1]
	for _, want := range []string{"<evidence>", "external, abstract only", "Library Paper One", "1. search_library", "Actions left: 3."} {
		if !strings.Contains(last, want) {
			t.Errorf("planner prompt missing %q:\n%s", want, last)
		}
	}
	if !strings.Contains(decider.schemas[0], actSearchExternal) {
		t.Error("with OpenAlex allowed, the schema offers the external actions")
	}
}

func TestResearchLoopLibraryOnly(t *testing.T) {
	st := newResearchState("q")
	decider := &scriptedDecider{actions: []researchAction{
		{Action: actSearchExternal, Query: "outside"},
		{Action: actFollowCitations, Paper: "P1", Direction: "references"},
		{Action: actSearchLibrary, Query: "never reached"},
	}}
	tools := &fakeTools{}
	ran, stop := researchLoop{allowExternal: false, decide: decider.decide, tools: tools}.run(context.Background(), st)
	if ran != 0 || stop != "invalid" {
		t.Errorf("ran %d, stop %q: actions it cannot take must not run, and two in a row end the loop", ran, stop)
	}
	if len(tools.searches) != 0 || len(tools.citedDOIs) != 0 {
		t.Error("no tool may run")
	}
	if strings.Contains(decider.schemas[0], actSearchExternal) || strings.Contains(decider.schemas[0], actFollowCitations) {
		t.Error("without OpenAlex the schema must not offer the external actions")
	}
	if !strings.Contains(decider.prompts[0], "unavailable (the user turned it off)") {
		t.Error("the planner is told why it cannot look outside")
	}
}

func TestResearchLoopRefusesRepeatsAndUnknownPapers(t *testing.T) {
	st := newResearchState("q")
	st.add([]Source{extSource("10.1/x", "Only External")})
	decider := &scriptedDecider{actions: []researchAction{
		{Action: actSearchLibrary, Query: "same search"},
		{Action: actSearchLibrary, Query: "  Same   search "},
		{Action: actReadPaper, Paper: "P1", Query: "x"},
	}}
	tools := &fakeTools{}
	ran, stop := researchLoop{allowExternal: true, decide: decider.decide, tools: tools}.run(context.Background(), st)
	if ran != 1 || stop != "invalid" || len(tools.searches) != 1 {
		t.Errorf("ran %d, stop %q, searches %v: a repeated search and reading an external paper must not run", ran, stop, tools.searches)
	}
	if obs := st.steps[1].observation; !strings.Contains(obs, "already taken") {
		t.Errorf("the planner is told about the repeat: %q", obs)
	}
}

func TestResearchLoopBudgetAndPlannerFailure(t *testing.T) {
	var rounds [][]researchAction
	for r := 0; r < maxResearchRounds; r++ {
		var round []researchAction
		for i := 0; i < maxParallelActions+1; i++ { // one more than a round may hold
			round = append(round, researchAction{Action: actSearchLibrary, Query: fmt.Sprintf("query %d-%d", r, i)})
		}
		rounds = append(rounds, round)
	}
	decider := &scriptedDecider{rounds: rounds}
	ran, stop := researchLoop{decide: decider.decide, tools: &fakeTools{}}.run(context.Background(), newResearchState("q"))
	if ran != maxResearchActions || stop != "budget" {
		t.Errorf("ran %d, stop %q; want the action budget to end it", ran, stop)
	}

	failing := &scriptedDecider{err: errors.New("model down")}
	if ran, stop := (researchLoop{decide: failing.decide, tools: &fakeTools{}}).run(context.Background(), newResearchState("q")); ran != 0 || stop != "planner_error" {
		t.Errorf("a failing planner must end the loop with the evidence so far: ran %d, stop %q", ran, stop)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, stop := (researchLoop{decide: (&scriptedDecider{}).decide, tools: &fakeTools{}}).run(ctx, newResearchState("q")); stop != "timeout" {
		t.Errorf("an expired budget ends the loop, got %q", stop)
	}
}

func TestResearchLoopRunsARoundAtOnce(t *testing.T) {
	// Each search waits until all three have started: run one at a time, they
	// would time out.
	var started int32
	all := make(chan struct{})
	var concurrent int32 = 1
	tools := &fakeTools{library: func(query string, _ []string) []Source {
		if atomic.AddInt32(&started, 1) == 3 {
			close(all)
		}
		select {
		case <-all:
		case <-time.After(2 * time.Second):
			atomic.StoreInt32(&concurrent, 0)
		}
		return []Source{{DocID: "doc-" + query, Description: "Paper " + query, Text: "text " + query, Page: 4, Score: 0.5}}
	}}
	decider := &scriptedDecider{rounds: [][]researchAction{{
		{Action: actSearchLibrary, Query: "a"},
		{Action: actSearchLibrary, Query: "b"},
		{Action: actSearchLibrary, Query: "c"},
	}}}
	var mu sync.Mutex
	var steps []agentStep
	loop := researchLoop{decide: decider.decide, tools: tools, onStep: func(s agentStep) {
		mu.Lock()
		steps = append(steps, s)
		mu.Unlock()
	}}
	ran, stop := loop.run(context.Background(), newResearchState("q"))
	if atomic.LoadInt32(&concurrent) == 0 {
		t.Fatal("a round's actions must run at the same time")
	}
	if ran != 3 || stop != "answer" || decider.calls != 2 {
		t.Fatalf("ran %d, stop %q, planner calls %d", ran, stop, decider.calls)
	}
	if len(steps) != 6 {
		t.Fatalf("steps = %+v", steps)
	}
	for i, s := range steps[:3] {
		if s.Status != "running" || s.Step != i+1 {
			t.Errorf("all three are reported running first, numbered in order: %+v", s)
		}
	}
	for _, s := range steps[3:] {
		if s.Status != "done" || len(s.Papers) != 1 || !s.Papers[0].New || s.Papers[0].Page != 4 || s.Papers[0].Passages != 1 {
			t.Errorf("a done step lists the paper it found: %+v", s)
		}
	}
	if !strings.Contains(decider.prompts[0], "up to 3 actions") && !strings.Contains(decider.prompts[0], "Choose this round's actions") {
		t.Errorf("planner prompt: %s", decider.prompts[0])
	}
}

func TestResearchLoopCollectsSeed(t *testing.T) {
	tools := &fakeTools{external: externalFind{sources: []Source{extSource("10.1/seed", "Seeded Paper")}}}
	var mu sync.Mutex
	var steps []agentStep
	onStep := func(s agentStep) {
		mu.Lock()
		steps = append(steps, s)
		mu.Unlock()
	}
	counter := &stepCounter{n: 1}
	seedAction := researchAction{Action: actSearchExternal, Query: "beyond"}
	release := make(chan struct{})
	slow := &slowTools{fakeTools: tools, release: release}
	seed := startAction(context.Background(), slow, "q", seedAction, nil, nil, agentStep{Step: counter.next(), Action: seedAction.Action, Label: actionLabel(seedAction, "")}, onStep)

	decider := &scriptedDecider{}
	decider.onCall = func() { close(release) }
	st := newResearchState("q")
	ran, stop := researchLoop{allowExternal: true, decide: decider.decide, tools: slow, onStep: onStep, steps: counter, seeds: []*pendingAction{seed}}.run(context.Background(), st)
	if ran != 1 || stop != "answer" {
		t.Errorf("ran %d, stop %q: the seed counts as an action, and the planner's answer still waits for it", ran, stop)
	}
	if !strings.Contains(decider.prompts[0], "still running") {
		t.Errorf("the planner is told what is still running:\n%s", decider.prompts[0])
	}
	if st.external != 1 {
		t.Errorf("the seed's paper is in the evidence: %d external", st.external)
	}
	if len(steps) != 2 || steps[0].Step != 2 || steps[1].Status != "done" || len(steps[1].Papers) != 1 || !steps[1].Papers[0].External || steps[1].Papers[0].URL == "" {
		t.Errorf("steps = %+v", steps)
	}
}

// slowTools holds external searches until released.
type slowTools struct {
	*fakeTools
	release chan struct{}
}

func (s *slowTools) searchExternal(ctx context.Context, q string, from, to int) (externalFind, error) {
	<-s.release
	return s.fakeTools.searchExternal(ctx, q, from, to)
}

func TestResearchRunSkipsUnneededSeed(t *testing.T) {
	var steps []agentStep
	run := &researchRun{question: "q", tools: &fakeTools{}, steps: &stepCounter{}, onStep: func(s agentStep) { steps = append(steps, s) }}
	run.startFirstSearch()
	run.startSeed(context.Background(), queryPlan{searchQuery: "beyond the library", queries: []string{"work beyond the library"}})
	run.finishFirstSearch(retrieval{sources: []Source{{DocID: "d1", Description: "One", Text: "x"}, {DocID: "d1", Description: "One", Text: "y", ChunkIndex: 1}}}, false)
	run.skipSeed()
	want := []string{"1 running", "2 running", "1 done", "2 skipped"}
	if len(steps) != len(want) {
		t.Fatalf("steps = %+v", steps)
	}
	for i, s := range steps {
		if got := fmt.Sprintf("%d %s", s.Step, s.Status); got != want[i] {
			t.Errorf("step event %d = %s, want %s", i, got, want[i])
		}
	}
	if !strings.Contains(steps[1].Label, "OpenAlex") || steps[2].Result != "Found 2 passages in 1 paper" || len(steps[2].Papers) != 1 || steps[2].Papers[0].Passages != 2 {
		t.Errorf("steps = %+v", steps)
	}
}

func TestParseResearchRound(t *testing.T) {
	round, err := parseResearchRound(`{"actions":[{"action":"search_library","query":" a ","paper":"","direction":"","authors":[],"year_from":0,"year_to":0},{"action":" ","query":"","paper":"","direction":"","authors":[],"year_from":0,"year_to":0}]}`)
	if err != nil || len(round) != 1 || round[0].Query != "a" {
		t.Errorf("round = %+v, %v", round, err)
	}
	if round, err := parseResearchRound(`{"actions":[]}`); err != nil || len(round) != 0 {
		t.Errorf("an empty round means answer: %+v, %v", round, err)
	}
	if round, err := parseResearchRound(`{"action":"answer","query":""}`); err != nil || len(round) != 1 || round[0].Action != actAnswer {
		t.Errorf("a bare action is one round: %+v, %v", round, err)
	}
	if _, err := parseResearchRound(`{}`); err == nil {
		t.Error("an object with neither is an error")
	}
}

func TestResearchStateAdd(t *testing.T) {
	st := newResearchState("q")
	var ext []Source
	for i := 0; i < maxExternalPapers+2; i++ {
		ext = append(ext, extSource("10.1/"+string(rune('a'+i)), "External "+string(rune('A'+i))))
	}
	papers, passages := st.add(ext)
	if st.external != maxExternalPapers || len(papers) != maxExternalPapers || passages != maxExternalPapers {
		t.Errorf("external papers capped at %d, got %d (%d passages)", maxExternalPapers, st.external, passages)
	}
	if papers, passages := st.add(ext[:1]); len(papers) != 0 || passages != 0 {
		t.Error("a source already held is not added again")
	}
	if p := st.paper(" p1 "); p == nil || !p.external {
		t.Errorf("labels resolve case-insensitively: %+v", p)
	}
}

func TestParseResearchAction(t *testing.T) {
	a, err := parseResearchAction("```json\n" + `{"action":"search_external","query":" q ","paper":"","direction":"","authors":[],"year_from":2024,"year_to":2019}` + "\n```")
	if err != nil {
		t.Fatal(err)
	}
	if a.Action != actSearchExternal || a.Query != "q" || a.YearFrom != 2019 || a.YearTo != 2024 {
		t.Errorf("action = %+v", a)
	}
	if _, err := parseResearchAction(`{"action":""}`); err == nil {
		t.Error("an empty action is an error")
	}
	if _, err := parseResearchAction(`nope`); err == nil {
		t.Error("invalid JSON is an error")
	}
	for _, allow := range []bool{true, false} {
		var v map[string]any
		if err := json.Unmarshal(researchActionSchema(allow), &v); err != nil {
			t.Errorf("schema (external %v) is not JSON: %v", allow, err)
		}
	}
}

func TestExternalSource(t *testing.T) {
	s, ok := externalSource(openalex.Work{DOI: "10.5555/ABC", Title: " A Title ", Authors: "X One; Y Two", PubYear: "2023", Venue: "Some Venue", Abstract: syntheticAbstract("x")})
	if !ok {
		t.Fatal("a work with a DOI, title and abstract must be usable")
	}
	if s.DocID != "external:10.5555/abc" || !s.External || s.ChunkIndex != -1 || s.Authors != "X One, Y Two" || s.URL != "https://doi.org/10.5555/abc" || s.Version != "2023" {
		t.Errorf("source = %+v", s)
	}
	if _, ok := externalSource(openalex.Work{DOI: "10.1/x", Title: "T", Abstract: "Too short."}); ok {
		t.Error("a short abstract is no evidence")
	}
	if _, ok := externalSource(openalex.Work{Title: "T", Abstract: syntheticAbstract("x")}); ok {
		t.Error("a work without a DOI cannot be added later, so it is not used")
	}
	if got := libraryDocIDs([]string{"d1", "external:10.1/x", "", "d2"}); len(got) != 2 || got[0] != "d1" || got[1] != "d2" {
		t.Errorf("library ids = %v", got)
	}
}

func TestExternalSourceInAnswerPrompt(t *testing.T) {
	sources := []Source{{DocID: "d1", FileName: "lib.pdf", Page: 4, Text: "library passage", ChunkIndex: 2}, extSource("10.1/ext", "Outside Paper")}
	msgs, ctx := buildAnswerMessages("q", sources, nil, nil, answerHistory{}, externalSourcesAppendix)
	for _, want := range []string{"[Paper 2]", "Origin: outside the library", "DOI: 10.1/ext", "[Source 2] Abstract (paper outside the library)", "Page: 4"} {
		if !strings.Contains(ctx, want) {
			t.Errorf("context missing %q:\n%s", want, ctx)
		}
	}
	if strings.Contains(ctx, "Page: 0") {
		t.Error("an external abstract has no page")
	}
	if !strings.Contains(msgs[0].Content, "Papers from outside the library") {
		t.Error("the external guidance must reach the system prompt")
	}
}

// External ids never reach the database: the documents table keys on UUID,
// and one non-UUID would fail the whole overview query.
func TestExternalSourcesStayOutOfLibraryLookups(t *testing.T) {
	ov, err := documentOverviews(withOverviewCache(context.Background()), []string{"external:10.1/x"})
	if err != nil || len(ov) != 0 {
		t.Errorf("overviews of external papers: %v, %v", ov, err)
	}
	ext := extSource("10.1/x", "Outside")
	if got := reusedSources(context.Background(), "user", "user", CollectionScope{}, []Source{ext}); len(got) != 1 {
		t.Errorf("an external paper carries over to a reformatting follow-up, got %d", len(got))
	}
	turn := priorTurn{Sources: []Source{ext, {DocID: "d1", Text: "t"}}}
	if got := turn.focusDocIDs(); len(got) != 1 || got[0] != "d1" {
		t.Errorf("focus = %v: an external paper cannot narrow a library search", got)
	}
}

type fakeOpenAlex struct {
	hits  []openalex.SearchHit
	works map[string]openalex.Work
	asked []string
}

func (f *fakeOpenAlex) SearchWorks(context.Context, string, int) ([]openalex.SearchHit, error) {
	return f.hits, nil
}
func (f *fakeOpenAlex) GetReferencedWorks(context.Context, string, int) ([]openalex.WorkRef, error) {
	return nil, nil
}
func (f *fakeOpenAlex) GetCitingWorks(context.Context, string, int) ([]openalex.CitingWork, error) {
	return nil, nil
}
func (f *fakeOpenAlex) EnrichByDOIs(_ context.Context, dois []string) (map[string]openalex.Work, error) {
	f.asked = append(f.asked, dois...)
	out := map[string]openalex.Work{}
	for _, d := range dois {
		if w, ok := f.works[d]; ok {
			out[d] = w
		}
	}
	return out, nil
}

func TestLiveToolsSearchExternal(t *testing.T) {
	hit := func(doi, year string) openalex.SearchHit {
		return openalex.SearchHit{WorkRef: openalex.WorkRef{DOI: doi, Title: "T " + doi, PubYear: year}}
	}
	oa := &fakeOpenAlex{
		hits: []openalex.SearchHit{hit("10.1/owned", "2022"), hit("10.1/old", "2010"), hit("10.1/new", "2023"), hit("", "2023"), hit("10.1/short", "2023")},
		works: map[string]openalex.Work{
			"10.1/new":   {DOI: "10.1/new", Title: "New Work", Abstract: syntheticAbstract("new")},
			"10.1/short": {DOI: "10.1/short", Title: "Short", Abstract: "Brief."},
		},
	}
	tools := &liveResearchTools{userID: "u", question: "q", oa: oa}
	tools.libraryOnce.Do(func() {})
	tools.library = newLibraryIndex([]db.LibraryPaperKey{{ID: "doc-owned", DOI: "10.1/owned"}})

	find, err := tools.searchExternal(context.Background(), "q", 2020, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(find.inLibrary) != 1 || find.inLibrary[0] != "doc-owned" {
		t.Errorf("owned paper = %v", find.inLibrary)
	}
	if len(find.sources) != 1 || find.sources[0].DOI != "10.1/new" {
		t.Errorf("external = %+v, want only the in-range work with an abstract", find.sources)
	}
	for _, d := range oa.asked {
		if d == "10.1/old" || d == "10.1/owned" {
			t.Errorf("fetched an abstract for %s, which is out of range or owned", d)
		}
	}
	if !inYears("2021", 2020, 2022) || inYears("2019", 2020, 0) || inYears("", 2020, 0) || !inYears("", 0, 0) {
		t.Error("inYears")
	}
}

func TestRecordResearchCountsExternalPapers(t *testing.T) {
	s := &AnswerStats{}
	s.recordResearch(triggerThinEvidence, 3, "answer", []Source{extSource("10.1/a", "A"), extSource("10.1/a", "A"), extSource("10.1/b", "B"), {DocID: "d"}})
	if s.ResearchTrigger != triggerThinEvidence || s.ResearchActions != 3 || s.ResearchStop != "answer" || s.ExternalPapers != 2 {
		t.Errorf("stats = %+v", s)
	}
	(*AnswerStats)(nil).recordResearch("x", 1, "x", nil)
}

func TestResearchDecision(t *testing.T) {
	on := researchSettings{enabled: true, openAlex: true}
	library := CollectionScope{}
	collection := CollectionScope{IDs: []string{"c1"}}
	found := retrieval{sources: []Source{{DocID: "d", Text: "t"}}}
	plan := func(r researchNeed) queryPlan { return queryPlan{research: r} }

	cases := []struct {
		name         string
		plan         queryPlan
		ret          retrieval
		evidence     evidenceLevel
		scope        CollectionScope
		rs           researchSettings
		wantTrigger  string
		wantExternal bool
	}{
		{"a well-answered lookup goes straight to the answer", plan(researchNone), found, evidenceStrong, library, on, "", false},
		{"thin evidence researches, outside too in a library-wide chat", plan(researchNone), found, evidenceWeak, library, on, triggerThinEvidence, true},
		{"a collection chat stays in its collection", plan(researchNone), found, evidenceWeak, collection, on, triggerThinEvidence, false},
		{"unless the question looks outward", plan(researchBeyond), found, evidenceStrong, collection, on, triggerBeyond, true},
		{"a chained question deepens even when the first search did well", plan(researchDeepen), found, evidenceStrong, library, on, triggerDeepen, true},
		{"a comparison with strong evidence already searched each side", queryPlan{research: researchDeepen, intent: intentCompare}, found, evidenceStrong, library, on, "", false},
		{"a comparison with weak evidence still researches", queryPlan{research: researchDeepen, intent: intentCompare}, found, evidenceWeak, library, on, triggerDeepen, true},
		{"nothing found: look outside", plan(researchNone), retrieval{}, evidenceNone, library, on, triggerNoEvidence, true},
		{"nothing found, nothing to search: answer as before", plan(researchNone), retrieval{}, evidenceNone, collection, on, "", false},
		{"the reader's OpenAlex opt-out keeps it in the library", plan(researchBeyond), found, evidenceStrong, library, researchSettings{enabled: true}, triggerBeyond, false},
		{"the install can turn it off", plan(researchBeyond), found, evidenceWeak, library, researchSettings{openAlex: true}, "", false},
		{"a reworked answer reuses its passages", plan(researchDeepen), retrieval{sources: found.sources, reused: true}, evidenceStrong, library, on, "", false},
		{"a degraded rerank has nothing to rank against", plan(researchDeepen), retrieval{sources: found.sources, degraded: true}, evidenceNone, library, on, "", false},
	}
	for _, c := range cases {
		trigger, external := researchDecision(c.plan, c.ret, c.evidence, c.scope, c.rs)
		if trigger != c.wantTrigger || external != c.wantExternal {
			t.Errorf("%s: got (%q, %v), want (%q, %v)", c.name, trigger, external, c.wantTrigger, c.wantExternal)
		}
	}
}

func TestResearchModeEnabled(t *testing.T) {
	t.Setenv("RESEARCH_MODE", "")
	if !researchModeEnabled() {
		t.Error("research decides per question by default")
	}
	t.Setenv("RESEARCH_MODE", " OFF ")
	if researchModeEnabled() {
		t.Error("RESEARCH_MODE=off turns it off")
	}
}

func TestParseQueryPlanResearch(t *testing.T) {
	raw := func(intent, followUp, research string) string {
		return `{"standalone_question":"q","follow_up":"` + followUp + `","intent":"` + intent + `","search_queries":["q"],"compare_targets":[],"authors":[],"year_from":0,"year_to":0,"research":"` + research + `"}`
	}
	for _, c := range []struct {
		intent, followUp, research string
		isFollowUp                 bool
		want                       researchNeed
	}{
		{"lookup", "none", "beyond_library", false, researchBeyond},
		{"survey", "none", "deepen", false, researchDeepen},
		{"lookup", "none", "none", false, researchNone},
		{"lookup", "none", "anything", false, researchNone},
		{"list_papers", "none", "beyond_library", false, researchNone},
		{"lookup", "reformat", "deepen", true, researchNone},
	} {
		plan, err := parseQueryPlan(raw(c.intent, c.followUp, c.research), "q", c.isFollowUp)
		if err != nil {
			t.Fatal(err)
		}
		if plan.research != c.want {
			t.Errorf("%s/%s/%s: research = %q, want %q", c.intent, c.followUp, c.research, plan.research, c.want)
		}
	}
	// A plan written without the field (an older model reply) needs none.
	if plan, err := parseQueryPlan(`{"standalone_question":"q","follow_up":"none","intent":"lookup","search_queries":["q"]}`, "q", false); err != nil || plan.research != researchNone {
		t.Errorf("missing field: %q, %v", plan.research, err)
	}
}

// The reference list marks an external paper already; the prose says so at
// most once rather than after every author mention (UI audit #28).
func TestExternalGuidanceMarksOutsidePapersOnce(t *testing.T) {
	if strings.Contains(externalSourcesAppendix, `(2023), not in your library, report`) {
		t.Error("the example still models the marker after every mention")
	}
	if !strings.Contains(externalSourcesAppendix, "at most once") {
		t.Error("the guidance must cap how often the prose says a paper is outside the library")
	}
}
