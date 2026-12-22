package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"

	"go.opentelemetry.io/otel/attribute"
	oteltrace "go.opentelemetry.io/otel/trace"

	"github.com/Jumpst3r/amberglow/backend/aiusage"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/rerank"
)

// When research runs (research.go).
//
// Nobody switches it on: the pipeline decides per question, after the first
// library search, from two signals. The query planner says whether one
// search is likely enough (queryPlan.research), and the evidence gate says
// how well that search did. A question one search answers well goes straight
// to the answer, as fast as ever; one that needs several searches, asks about
// work beyond the library, or found too little, is researched first.
//
// Looking outside the library (OpenAlex) needs the reader's OpenAlex
// integration on, and either a library-wide chat or a question that asks
// about work beyond the library: a chat scoped to a collection stays in it
// unless the question itself looks outward.

// researchSettings is what this request allows research to do.
type researchSettings struct {
	// enabled is the install's RESEARCH_MODE (researchModeEnabled).
	enabled bool
	// openAlex is the reader's OpenAlex integration setting, or, when set,
	// lookup reads it (on first use).
	openAlex bool
	lookup   func() bool
	// requested is set when the reader asked for this question to be
	// researched (Research deeper): it runs whatever the plan and the first
	// search say, and may look outside even a collection-scoped chat.
	requested bool
	// stop, when closed, ends research early and answers from what it
	// gathered (Answer now).
	stop <-chan struct{}
}

func (rs researchSettings) allowsOpenAlex() bool {
	if rs.lookup != nil {
		return rs.lookup()
	}
	return rs.openAlex
}

// researchModeEnabled reads RESEARCH_MODE: "off" turns research off for the
// install (each research question costs several more model calls); anything
// else, unset included, leaves it to decide per question.
func researchModeEnabled() bool {
	return !strings.EqualFold(strings.TrimSpace(os.Getenv("RESEARCH_MODE")), "off")
}

// Why an answer was researched (AnswerStats.ResearchTrigger).
const (
	triggerDeepen       = "deepen"
	triggerBeyond       = "beyond_library"
	triggerThinEvidence = "thin_evidence"
	triggerNoEvidence   = "no_evidence"
	triggerRequested    = "requested"
)

// researchDecision returns why this question should be researched ("" when
// it should not) and whether research may look outside the library.
func researchDecision(plan queryPlan, ret retrieval, evidence evidenceLevel, scope CollectionScope, rs researchSettings) (trigger string, external bool) {
	// Research ranks what it gathers with the reranker, which has just
	// failed: the answer goes ahead from the first search, its evidence
	// graded on the retrieval scale (assessEvidence).
	if !rs.enabled || ret.degraded {
		return "", false
	}
	// Asked for, it starts from whatever the first search found, reused
	// passages included, and looks outside wherever the reader allows it.
	if rs.requested {
		return triggerRequested, rs.allowsOpenAlex()
	}
	// A reworked answer reuses its passages: not worth researching unasked.
	if ret.reused {
		return "", false
	}
	external = (scope.Empty() || plan.research == researchBeyond) && rs.allowsOpenAlex()
	switch {
	case plan.research == researchBeyond:
		return triggerBeyond, external
	case plan.research == researchDeepen && !(plan.intent == intentCompare && evidence == evidenceStrong):
		// A comparison already searched each compared item on its own
		// (retrieveCompare): with strong evidence that is the deeper search.
		return triggerDeepen, external
	case evidence == evidenceWeak:
		return triggerThinEvidence, external
	case evidence == evidenceNone && (external || len(ret.sources) > 0):
		return triggerNoEvidence, external
	}
	return "", false
}

// researchFirstStepResult is the reader-facing result of the first search
// once research has decided to go on: why it is going on.
func researchFirstStepResult(trigger, found string) string {
	switch trigger {
	case triggerThinEvidence, triggerNoEvidence:
		return found + ", not enough to answer well"
	case triggerBeyond:
		return found + "; the question reaches beyond your library"
	case triggerRequested:
		return found + "; researching further, as you asked"
	default:
		return found + "; the question needs more than one search"
	}
}

// researchRun is one answer's research plumbing, set up before the first
// search so an action can start alongside it.
type researchRun struct {
	question string
	tools    researchTools
	steps    *stepCounter
	onStep   func(agentStep)
	// first is the first library search's step, as last reported.
	first agentStep
	// seed is an OpenAlex search started before the planner asked for it.
	seed *pendingAction

	// log is every step as last reported, kept for the saved answer
	// (AnswerStats.ResearchSteps) so the reader can see afterwards how it
	// was researched.
	mu  sync.Mutex
	log map[int]agentStep
}

func newResearchRun(question, userID string, scope CollectionScope, emit func(SSEEvent)) *researchRun {
	r := &researchRun{
		question: question,
		tools:    newLiveResearchTools(userID, scope, question),
		steps:    &stepCounter{},
	}
	r.onStep = r.recording(agentStepEmitter(emit))
	return r
}

// recording wraps a step reporter so every step's last report is kept.
func (r *researchRun) recording(report func(agentStep)) func(agentStep) {
	return func(s agentStep) {
		r.mu.Lock()
		if r.log == nil {
			r.log = map[int]agentStep{}
		}
		r.log[s.Step] = s
		r.mu.Unlock()
		report(s)
	}
}

// trail is the steps reported, in step order, without those skipped as not
// needed (a seed research did not use).
func (r *researchRun) trail() []agentStep {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]agentStep, 0, len(r.log))
	for _, s := range r.log {
		if s.Status == "skipped" && s.Result == "Not needed" {
			continue
		}
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Step < out[j].Step })
	return out
}

// startFirstSearch reports the first library search as running.
func (r *researchRun) startFirstSearch() {
	r.first = agentStep{Step: r.steps.next(), Action: actSearchLibrary, Label: "Searching your library", Status: "running"}
	r.onStep(r.first)
}

// finishFirstSearch reports what the first library search found.
func (r *researchRun) finishFirstSearch(ret retrieval, failed bool) {
	s := r.first
	switch {
	case failed:
		s.Status, s.Result = "failed", "Didn't complete"
	case ret.reused:
		s.Label, s.Status = "Reusing the previous answer's sources", "done"
		s.Result = foundSummary(ret.sources)
	default:
		s.Label, s.Status = "Searched your library", "done"
		s.Result = foundSummary(ret.sources)
	}
	s.Papers = stepPapersFrom(ret.sources)
	r.first = s
	r.onStep(s)
}

func foundSummary(sources []Source) string {
	if len(sources) == 0 {
		return "Nothing relevant found"
	}
	docs := map[string]bool{}
	for _, s := range sources {
		docs[s.DocID] = true
	}
	return fmt.Sprintf("Found %d passage%s in %d paper%s", len(sources), plural(len(sources)), len(docs), plural(len(docs)))
}

// startSeed starts an OpenAlex search for the question without waiting for
// the planner to ask: for a question that plainly reaches beyond the library
// it runs alongside the first library search, otherwise alongside the
// planner's first decision. The loop collects it with its first round.
func (r *researchRun) startSeed(ctx context.Context, plan queryPlan) {
	if r.seed != nil {
		return
	}
	query := seedQuery(plan)
	if query == "" {
		return // the planner chooses its own search, if any
	}
	a := researchAction{Action: actSearchExternal, Query: query, YearFrom: plan.filter.YearFrom, YearTo: plan.filter.YearTo}
	a, _ = normalizeAction(a)
	step := agentStep{Step: r.steps.next(), Action: a.Action, Label: actionLabel(a, "")}
	r.seed = startAction(ctx, r.tools, r.question, a, nil, nil, step, r.onStep)
}

// seedQuery is what the early OpenAlex search looks for: the plan's first
// keyword query, or "" when the plan has none (no early search then). OpenAlex
// ranks works by the words they share with the search, so a whole question
// ("which of the previously cited papers also…") finds papers that happen to
// share its filler words; the planner's keyword variants name the subject.
// And search terms, not the reader's question as asked, are what the privacy
// policy says OpenAlex receives.
func seedQuery(plan queryPlan) string {
	for _, q := range plan.queries {
		if q = strings.TrimSpace(q); q != "" && !sameQuery(q, plan.searchQuery) {
			return q
		}
	}
	return ""
}

// skipSeed reports a seed as not needed when research does not run after all.
func (r *researchRun) skipSeed() {
	if r.seed == nil {
		return
	}
	r.seed.cancel()
	s := r.seed.step
	s.Status, s.Result = "skipped", "Not needed"
	r.onStep(s)
	r.seed = nil
}

// noteExternalUnused tells the reader, on each step that found papers
// outside the library, that none of them was relevant enough to answer from.
func (r *researchRun) noteExternalUnused() {
	r.mu.Lock()
	var steps []agentStep
	for _, s := range r.log {
		if s.Action != actSearchExternal || s.Status != "done" {
			continue
		}
		for _, p := range s.Papers {
			if p.External {
				steps = append(steps, s)
				break
			}
		}
	}
	r.mu.Unlock()
	sort.Slice(steps, func(i, j int) bool { return steps[i].Step < steps[j].Step })
	for _, s := range steps {
		s.Result += "; " + externalUnusedNote
		r.onStep(s)
	}
}

// externalUnusedNote ends the result of a step whose outside papers the
// answer could not use.
const externalUnusedNote = "none relevant enough to use in the answer"

// seedEarly reports whether an OpenAlex search can start with the first
// library search: the planner says the question reaches beyond the library,
// and the reader allows it. researchDecision then always researches, with
// external access, unless the first search turns out degraded.
func seedEarly(plan queryPlan, rs researchSettings) bool {
	return rs.enabled && plan.research == researchBeyond && rs.allowsOpenAlex()
}

// researchFurther runs the research loop from the first search's results
// and returns the answer's sources: everything gathered, ranked once against
// the question.
//
// SSE: a "research" stage (with the trigger as its reason) around the loop,
// "agent_step" events, then "rerank" again for the final ranking.
func researchFurther(ctx context.Context, id string, scope CollectionScope, hist answerHistory, plan queryPlan, first retrieval, trigger string, external bool, rs researchSettings, run *researchRun, emit func(SSEEvent)) (sources []Source, degraded bool) {
	span := oteltrace.SpanFromContext(ctx)
	span.SetAttributes(
		attribute.Bool("rag.research", true),
		attribute.String("rag.research.trigger", trigger),
		attribute.Bool("rag.research.external_allowed", external),
	)
	emitResearchStage(emit, "running", trigger)

	// Too little in the library: look outside at once rather than after the
	// planner's first decision.
	if external && (trigger == triggerThinEvidence || trigger == triggerNoEvidence || trigger == triggerBeyond || trigger == triggerRequested) {
		run.startSeed(ctx, plan)
	}

	st := newResearchState(run.question)
	obs, _, _ := libraryObservation(st, first.sources)
	// A follow-up continues an answer that may rest on papers from outside
	// the library: "which of these…" asks about them, and only their
	// abstracts, saved with that answer, hold them. They join the evidence
	// as found, so the planner sees them and need not search them up again.
	if prior := hist.priorExternalSources(); len(prior) > 0 && !first.reused {
		before := len(st.sources)
		if labels := st.carryOver(prior); len(labels) > 0 {
			st.steps = append(st.steps, researchStep{
				action:      researchAction{Action: actCarriedOver},
				observation: "papers from outside the library the previous answer cited, with their abstracts (all there is of them): " + strings.Join(labels, ", ") + "; searching for them again finds nothing new",
			})
			run.onStep(agentStep{
				Step: run.steps.next(), Action: actCarriedOver, Label: "Kept the papers from the previous answer",
				Status: "done", Result: fmt.Sprintf("%d paper%s outside your library", len(labels), plural(len(labels))),
				Papers: st.stepPapers(st.sources[before:], labels),
			})
		}
	}
	// The first search was reranked against this same question, except a
	// comparison's per-item searches.
	if !first.reused && plan.intent != intentCompare && sameQuery(plan.searchQuery, run.question) {
		st.markScored(first.sources)
	}
	st.steps = append(st.steps, researchStep{action: researchAction{Action: actSearchLibrary, Query: plan.searchQuery}, observation: obs})
	firstStep := run.first
	firstStep.Result = researchFirstStepResult(trigger, firstStep.Result)
	run.onStep(firstStep)

	loop := researchLoop{
		allowExternal: external,
		conversation:  hist.plannerContext(),
		scope:         scope.PromptContext(),
		decide:        llmResearchDecider,
		tools:         run.tools,
		onStep:        run.onStep,
		steps:         run.steps,
		stop:          rs.stop,
	}
	if run.seed != nil {
		loop.seeds = []*pendingAction{run.seed}
		run.seed = nil
	}
	actions, stop := loop.run(ctx, st)
	emitResearchStage(emit, "done", trigger)

	// One ranking of everything gathered against the question, so passages
	// found by different searches, and abstracts, compete on one scale.
	emitStage(emit, "rerank", "running")
	var ext externalSelection
	sources, degraded, ext = selectResearchContext(ctx, run.question, st.sources, st.scored)
	emitStage(emit, "rerank", "done")
	if degraded {
		logging.Ctx(ctx).Warnf("[conversation %s] research: final ranking degraded", id)
	}
	span.SetAttributes(ext.attrs()...)
	// Outside papers were found but none is relevant enough to answer from:
	// the steps that found them say so, rather than the papers vanishing
	// between the timeline and the answer.
	if ext.found > 0 && ext.inContext == 0 {
		run.noteExternalUnused()
	}
	stats := statsFrom(ctx)
	stats.recordResearch(trigger, actions, stop, sources)
	stats.recordResearchSteps(run.trail())
	span.SetAttributes(attribute.Int("rag.research.final_sources", len(sources)))
	return sources, degraded
}

// researchReserveMicros is what an allowance needs left for a researched
// answer: the answer's own reserve, and the planner's rounds and the
// searches' reranking on top (a generous count of light-model calls).
func researchReserveMicros() int64 {
	return aiusage.AnswerReserveMicros() + researchReserveLightCalls*aiusage.LightReserveMicros()
}

// researchReserveLightCalls is the light-model calls research is budgeted
// as: the planner's rounds, with room for the rest of what it runs.
const researchReserveLightCalls = 2 * maxResearchRounds

// researchCreditsMessage is the reader's warning when research was skipped
// for want of credits.
const researchCreditsMessage = "Your AI credits are running low, so this answer comes from a single search of your library instead of deeper research."

func emitResearchStage(emit func(SSEEvent), status, reason string) {
	data, _ := json.Marshal(map[string]string{"stage": "research", "status": status, "reason": reason})
	emit(SSEEvent{Event: "stage", Data: string(data)})
}

// emitPlan sends the query plan: what the question was read as and the
// searches it will run, for the reader's timeline.
func emitPlan(emit func(SSEEvent), plan queryPlan) {
	queries := plan.queries
	if len(queries) > 4 {
		queries = queries[:4]
	}
	data, _ := json.Marshal(map[string]interface{}{
		"standalone": plan.standalone,
		"queries":    queries,
		"intent":     string(plan.intent),
		"research":   string(plan.research),
	})
	emit(SSEEvent{Event: "plan", Data: string(data)})
}

// selectResearchSources ranks the gathered pool against the question and
// keeps the answer's context. Passages already reranked against the question
// (scored) keep their scores; only the rest are sent to the reranker, and all
// then compete on the one scale.
//
// If that ranking fails, each passage keeps the score its own search gave it
// (every action reranks what it finds), so the evidence gate still has scores
// to judge: degraded then only means the reader is warned, not that the
// answer is refused.
func selectResearchSources(ctx context.Context, question string, pool []Source, scored map[string]bool) ([]Source, bool) {
	sources, degraded, _ := selectResearchContext(ctx, question, pool, scored)
	return sources, degraded
}

// selectResearchContext is selectResearchSources, also reporting what
// became of the papers from outside the library in the pool.
func selectResearchContext(ctx context.Context, question string, pool []Source, scored map[string]bool) ([]Source, bool, externalSelection) {
	if len(pool) == 0 {
		return nil, false, externalSelection{}
	}
	var kept, fresh []Source
	for _, s := range pool {
		if scored[sourceKey(s)] && rerank.Configured() {
			kept = append(kept, s)
		} else {
			fresh = append(fresh, s)
		}
	}
	ranked, degraded := kept, false
	if len(fresh) > 0 {
		topK := researchTopK
		if len(kept) > 0 {
			topK = len(fresh) // every fresh passage needs its score to compete
		}
		r, d, err := rerankSources(ctx, question, fresh, topK, researchTopK, nil)
		if err != nil || d {
			if err != nil {
				logging.Ctx(ctx).Warnf("[research] final ranking failed (keeping each search's scores): %v", err)
			}
			r, d = fresh, true
		}
		ranked, degraded = append(append([]Source(nil), kept...), r...), d
	}
	if len(kept) > 0 || degraded {
		sort.SliceStable(ranked, func(i, j int) bool { return ranked[i].Score > ranked[j].Score })
	}
	ranked = demoteNoiseSections(ranked, question)
	all := ranked
	if !degraded {
		ranked = relevantFloor(ranked)
	}
	selected, ext := reserveExternalSlots(all, diversifyTopK(ranked, researchTopK, researchPerDoc), researchTopK)
	return selected, degraded, ext
}

// maxReservedExternal is how many of a researched answer's context slots
// are held for papers from outside the library, one passage (its abstract)
// per paper. A library with many relevant passages otherwise fills every
// slot: an abstract states a paper's point once, while the library's papers
// bring three to five passages each, so outside papers that clear the
// evidence gate lost their places to a library paper's fourth passage.
const maxReservedExternal = 4

// externalSelection is what became of the outside papers research found,
// counted per paper: found in the pool, in the answer's context, and left
// out because their best score is under the evidence gate (belowGate) or the
// reserved slots were taken by better-scored outside papers (reserveFull).
type externalSelection struct {
	found, inContext, belowGate, reserveFull int
}

func (e externalSelection) attrs() []attribute.KeyValue {
	return []attribute.KeyValue{
		attribute.Int("rag.research.external_found", e.found),
		attribute.Int("rag.research.external_in_context", e.inContext),
		attribute.Int("rag.research.external_dropped", e.belowGate+e.reserveFull),
		attribute.Int("rag.research.external_dropped.below_gate", e.belowGate),
		attribute.Int("rag.research.external_dropped.reserve_full", e.reserveFull),
	}
}

// reserveExternalSlots makes room in selected (the context picked from
// ranked, in score order) for the outside papers whose best passage clears
// minimumAnswerEvidenceScore, up to maxReservedExternal of them counting
// those already selected, best first.
//
// The library's best evidence stays: a reserved paper takes a free slot
// (selected shorter than topK), else the place of the lowest-scored library
// passage of a paper that keeps another passage in the context, else it is
// added past topK. No library paper loses its last passage to one. The
// result stays in score order.
func reserveExternalSlots(ranked, selected []Source, topK int) ([]Source, externalSelection) {
	best := map[string]Source{}
	var order []string
	for _, s := range ranked {
		if !s.External {
			continue
		}
		b, ok := best[s.DocID]
		if !ok {
			order = append(order, s.DocID)
		}
		if !ok || s.Score > b.Score {
			best[s.DocID] = s
		}
	}
	var ext externalSelection
	ext.found = len(order)
	if ext.found == 0 {
		return selected, ext
	}
	in := map[string]bool{}
	for _, s := range selected {
		if s.External {
			in[s.DocID] = true
		}
	}
	var candidates []Source
	for _, id := range order {
		if !in[id] && best[id].Score >= minimumAnswerEvidenceScore {
			candidates = append(candidates, best[id])
		}
	}
	sort.SliceStable(candidates, func(i, j int) bool { return candidates[i].Score > candidates[j].Score })

	out := append([]Source(nil), selected...)
	for _, c := range candidates {
		if len(in) >= maxReservedExternal {
			break
		}
		if len(out) >= topK {
			if v := displaceableLibraryPassage(out); v >= 0 {
				out = append(out[:v], out[v+1:]...)
			}
		}
		out = insertByScore(out, c)
		in[c.DocID] = true
	}

	for _, id := range order {
		switch {
		case in[id]:
			ext.inContext++
		case best[id].Score < minimumAnswerEvidenceScore:
			ext.belowGate++
		default:
			ext.reserveFull++
		}
	}
	return out, ext
}

// displaceableLibraryPassage is the index of the lowest-scored library
// passage in sources whose paper has another passage there, or -1.
func displaceableLibraryPassage(sources []Source) int {
	perDoc := map[string]int{}
	for _, s := range sources {
		perDoc[s.DocID]++
	}
	for i := len(sources) - 1; i >= 0; i-- {
		if s := sources[i]; !s.External && perDoc[s.DocID] > 1 {
			return i
		}
	}
	return -1
}

// insertByScore inserts s into sources, kept in descending score order,
// after every passage scored at least as high.
func insertByScore(sources []Source, s Source) []Source {
	i := sort.Search(len(sources), func(i int) bool { return sources[i].Score < s.Score })
	sources = append(sources, Source{})
	copy(sources[i+1:], sources[i:])
	sources[i] = s
	return sources
}

// researchFloor is the reranker score a passage needs to reach a researched
// answer's context, once there are enough that clear it. Research gathers
// widely (several searches, citations, outside abstracts) and the context
// would otherwise fill up to researchTopK with whatever scored least badly:
// passages from papers beside the point, read by the writer as evidence.
const researchFloor = minimumPartialEvidenceScore

// researchFloorMin is how many passages the floor always leaves, so a
// question with little relevant evidence still has its best few.
const researchFloorMin = 4

// relevantFloor drops the passages below researchFloor from ranked, past its
// first researchFloorMin, keeping the order.
func relevantFloor(ranked []Source) []Source {
	out := make([]Source, 0, len(ranked))
	for i, s := range ranked {
		if i < researchFloorMin || s.Score >= researchFloor {
			out = append(out, s)
		}
	}
	return out
}

func agentStepEmitter(emit func(SSEEvent)) func(agentStep) {
	return func(s agentStep) {
		data, _ := json.Marshal(s)
		emit(SSEEvent{Event: "agent_step", Data: string(data)})
	}
}
