package conversation

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"

	"go.opentelemetry.io/otel/attribute"
	oteltrace "go.opentelemetry.io/otel/trace"
	"golang.org/x/sync/errgroup"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/rag"
	"github.com/Jumpst3r/amberglow/backend/rerank"
)

// The multi-paper retrieval stage. It turns a query plan into the passages
// the answer is written from, according to how the question relates to the
// conversation and what kind of answer it wants:
//
//   - a reformat follow-up reuses the previous answer's passages and
//     retrieves nothing;
//   - a drill-down searches only the papers the previous answer cited,
//     falling back to the whole scope when they hold nothing relevant;
//   - an elaborating follow-up searches the whole scope but adds ranked
//     lists from those papers to the fusion, so they are favoured;
//   - an author or year the question names narrows the search to the
//     matching papers, unless that leaves nothing relevant;
//   - a comparison is retrieved per compared item, each with a guaranteed
//     share of the context;
//   - a survey or list of papers retrieves for breadth (see shapeFor).

// retrieval is what the retrieval stage hands to answer generation.
type retrieval struct {
	sources  []Source
	degraded bool
	// reused is set when the passages were carried over from the previous
	// turn and nothing was retrieved.
	reused bool
	// strategy names what ran, for traces and stats: "reuse", "drill_down",
	// "compare", "breadth" or "standard", with "+focus" or "+filter" when a
	// focus or metadata filter applied.
	strategy string
	metrics  *pipelineMetrics
}

// evidenceLevel grades what retrieval found against the answer gate.
type evidenceLevel int

const (
	// evidenceNone: nothing to answer from; the reader gets a refusal that
	// names the closest papers.
	evidenceNone evidenceLevel = iota
	// evidenceWeak: only loosely related passages; the answer says what is
	// missing and gives what they support (weakEvidenceAppendix).
	evidenceWeak
	// evidenceStrong: at least one passage clears minimumAnswerEvidenceScore.
	evidenceStrong
)

func (l evidenceLevel) String() string {
	switch l {
	case evidenceStrong:
		return "strong"
	case evidenceWeak:
		return "weak"
	default:
		return "none"
	}
}

// minimumPartialEvidenceScore is the reranker score below which retrieval is
// treated as having found nothing. Between it and minimumAnswerEvidenceScore
// the question is answered in thin-evidence mode instead of refused. Like
// minimumAnswerEvidenceScore it is a gate on the best passage's own score,
// not the relevance threshold (which keeps a floor of weak tail results and
// so says nothing about whether any passage is relevant). Recalibrate both on
// evaluation data when the reranker model changes.
const minimumPartialEvidenceScore float32 = 0.2

// The evidence lines on the retrieval scale, read when the rerank failed:
// the best text-vector cosine between a passage and any of the question's
// search variants (Source.retrievalScore). The fused retrieval score the
// passages are ordered by is a rank fusion (RRF), the same for the top
// passage of any search however poor, so it cannot grade evidence; the
// cosine can, if less sharply than the reranker.
//
// They hold for the default embedding model (text-embedding-3-large, cosine
// over 3072 dimensions), where a passage that answers a research question
// typically scores 0.5 to 0.7 against it, one on a neighbouring subject in
// the same field 0.3 to 0.45, and one on an unrelated subject below 0.25.
// The partial line sits low on purpose: a wrong "weak" costs a thin-evidence
// answer whose every part must still carry a verified quote, a wrong "none"
// refuses a question the library answers. The strong line sits where a
// passage plainly addresses the question, as minimumAnswerEvidenceScore does
// on the reranker's scale. No trace recorded both scales for the same
// passages before rag.retrieval.best_text_score (the search span) and
// rag.evidence.retrieval.best_score (the pipeline span) were added beside
// the rerank scores: recalibrate from those, or from rag_query_metrics
// (text_dense_scores against rerank_scores), and whenever the embedding
// model changes.
const (
	retrievalStrongEvidenceScore  float32 = 0.55
	retrievalPartialEvidenceScore float32 = 0.35
)

// evidenceScale is the score the evidence gate grades, and its two lines.
type evidenceScale struct {
	name            string
	strong, partial float32
	score           func(Source) float32
}

var (
	rerankEvidence = evidenceScale{
		name: "rerank", strong: minimumAnswerEvidenceScore, partial: minimumPartialEvidenceScore,
		score: func(s Source) float32 { return s.Score },
	}
	retrievalEvidence = evidenceScale{
		name: "retrieval", strong: retrievalStrongEvidenceScore, partial: retrievalPartialEvidenceScore,
		score: func(s Source) float32 { return s.retrievalScore },
	}
)

// evidenceScaleFor is the scale the sources' scores are on: the reranker's,
// or the retrieval scale after a failed rerank. ok is false when there is no
// scale: no reranker on the install.
func evidenceScaleFor(rerankDegraded bool) (evidenceScale, bool) {
	switch {
	case rerankDegraded:
		return retrievalEvidence, true
	case rerank.Configured():
		return rerankEvidence, true
	}
	return evidenceScale{}, false
}

// bestOn is the best score on scale among sources with text. ok is false
// when none has one; on the retrieval scale a passage the search did not
// score (0) has none.
func bestOn(sources []Source, scale evidenceScale) (best float32, ok bool) {
	for _, s := range sources {
		if strings.TrimSpace(s.Text) == "" {
			continue
		}
		v := scale.score(s)
		if scale.name == retrievalEvidence.name && v <= 0 {
			continue
		}
		if !ok || v > best {
			best, ok = v, true
		}
	}
	return best, ok
}

// assessEvidence is the evidence gate, the server-side second half of the
// request guard: a router can be fooled or mistaken, but it cannot authorize
// an answer without a relevant corpus passage. A weak passage authorizes only
// a thin-evidence answer, which must say what the library lacks; either way
// grounding is enforced again on the answer side, where every part shown
// must carry a quote verified against the sources.
//
// The passages are graded on the reranker's scores. When the rerank failed
// they are graded on their retrieval scores instead, against lines set for
// that scale (retrievalStrongEvidenceScore): a reranker outage alone does not
// turn a question the library answers into "not enough support". Passages
// the search did not score are refused, as before. An install without a
// reranker has no score on either scale: there any retrieved text counts,
// and grounding rests on the answer side alone.
func assessEvidence(sources []Source, rerankDegraded bool) evidenceLevel {
	scale, scored := evidenceScaleFor(rerankDegraded)
	if !scored {
		for _, s := range sources {
			if strings.TrimSpace(s.Text) != "" {
				return evidenceStrong
			}
		}
		return evidenceNone
	}
	best, ok := bestOn(sources, scale)
	switch {
	case !ok:
		return evidenceNone
	case best >= scale.strong:
		return evidenceStrong
	case best >= scale.partial:
		return evidenceWeak
	default:
		return evidenceNone
	}
}

// firstSearchOf is what the first library search's sources say about how
// directly the library covers the question: the best score assessEvidence
// grades, on its scale. The zero value (scored false) when there is none to
// read: no sources, no reranker, or a failed rerank whose passages carry no
// retrieval score.
func firstSearchOf(sources []Source, rerankDegraded bool) firstSearch {
	scale, ok := evidenceScaleFor(rerankDegraded)
	if !ok {
		return firstSearch{}
	}
	best, ok := bestOn(sources, scale)
	if !ok {
		return firstSearch{}
	}
	return firstSearch{best: best, scored: true, retrievalScale: rerankDegraded}
}

// evidenceScoreAttrs records the scores assessEvidence decides on, so its
// thresholds can be calibrated from traces: the scale, the best score, the
// mean of the top three, and how many passages clear the strong line; and
// the best retrieval score beside the rerank scores, so the retrieval scale
// can be calibrated against the reranker's. Nothing is recorded for
// unscored sources (no reranker).
func evidenceScoreAttrs(sources []Source, rerankDegraded bool) []attribute.KeyValue {
	scale, ok := evidenceScaleFor(rerankDegraded)
	if !ok {
		return nil
	}
	scores := make([]float64, 0, len(sources))
	strong := 0
	for _, s := range sources {
		if strings.TrimSpace(s.Text) == "" {
			continue
		}
		v := scale.score(s)
		if scale.name == retrievalEvidence.name && v <= 0 {
			continue
		}
		scores = append(scores, float64(v))
		if v >= scale.strong {
			strong++
		}
	}
	if len(scores) == 0 {
		return nil
	}
	sort.Sort(sort.Reverse(sort.Float64Slice(scores)))
	top := scores[:min(3, len(scores))]
	var sum float64
	for _, v := range top {
		sum += v
	}
	// The rerank scale keeps the keys it always had; the retrieval scale's
	// are apart, so the two are never read as one.
	prefix := "rag.evidence."
	if scale.name == retrievalEvidence.name {
		prefix = retrievalEvidenceAttrPrefix
	}
	attrs := []attribute.KeyValue{
		attribute.String("rag.evidence.scale", scale.name),
		attribute.Float64(prefix+"best_score", scores[0]),
		attribute.Float64(prefix+"top3_mean", sum/float64(len(top))),
		attribute.Int(prefix+"strong_passages", strong),
	}
	if scale.name != retrievalEvidence.name {
		if best, ok := bestOn(sources, retrievalEvidence); ok {
			attrs = append(attrs, attribute.Float64(retrievalEvidenceAttrPrefix+"best_score", float64(best)))
		}
	}
	return attrs
}

// retrievalEvidenceAttrPrefix names the retrieval scale's evidence scores
// on the pipeline span.
const retrievalEvidenceAttrPrefix = "rag.evidence.retrieval."

// reusedSources returns the previous turn's passages for another answer,
// keeping only those the current question could have retrieved itself:
//
//   - the paper is still searchUserID's and not in the trash (stored text is
//     not a reason to keep answering from a paper the reader removed);
//   - reader, who is asking now, may still read it (db.DocumentAccess): a
//     collaborator removed from a shared collection since the last turn does
//     not keep its passages;
//   - it is inside the current scope, when there is one: a follow-up
//     narrowed to one collection or paper set is not answered from papers
//     outside it.
//
// An external paper (from research) was never in the library: its abstract
// carries over as it was. With no reader, no library passage carries over.
// nil when none remain or a check fails; the caller retrieves.
//
// Neighbour expansion at answer time (fetchNeighborChunks) works from the
// sources returned here, so it is held to the same papers.
func reusedSources(ctx context.Context, reader, searchUserID string, scope CollectionScope, prev []Source) []Source {
	var ids []string
	seen := make(map[string]bool)
	for _, s := range prev {
		if s.DocID != "" && !seen[s.DocID] {
			seen[s.DocID] = true
			ids = append(ids, s.DocID)
		}
	}
	allowed, err := reusableDocIDs(reader, searchUserID, scope, libraryDocIDs(ids))
	if err != nil {
		logging.Ctx(ctx).Warnf("[retrieval] checking reused passages failed (retrieving instead): %v", err)
		return nil
	}
	var out []Source
	for _, s := range prev {
		if strings.TrimSpace(s.Text) == "" {
			continue
		}
		if s.External || allowed[s.DocID] {
			out = append(out, s)
		}
	}
	return out
}

// reusableDocIDs is the library half of reusedSources: which of ids pass all
// three checks.
func reusableDocIDs(reader, searchUserID string, scope CollectionScope, ids []string) (map[string]bool, error) {
	allowed := make(map[string]bool, len(ids))
	if len(ids) == 0 || reader == "" {
		return allowed, nil
	}
	live, err := db.LiveDocumentIDs(searchUserID, ids)
	if err != nil {
		return nil, err
	}
	var candidates []string
	for _, id := range ids {
		if live[id] {
			candidates = append(candidates, id)
		}
	}
	if len(candidates) == 0 {
		return allowed, nil
	}
	var inScope map[string]bool
	if !scope.Empty() {
		inScope, err = db.DocumentIDsInCollections(candidates, scope.IDs)
		if err != nil {
			return nil, err
		}
		for _, id := range scope.DocIDs {
			inScope[id] = true
		}
	}
	readable := db.ReadableDocumentIDs(reader, candidates)
	for _, id := range candidates {
		if readable[id] && (inScope == nil || inScope[id]) {
			allowed[id] = true
		}
	}
	return allowed, nil
}

// retrieveMultiDoc runs the retrieval stage for the multi-paper pipelines.
//
// onSearched, when set, is called once, when the first search has returned
// and reranking begins (the streaming pipeline marks its stages with it).
func retrieveMultiDoc(ctx context.Context, plan queryPlan, hist answerHistory, userID string, scope CollectionScope, onSearched func()) (retrieval, error) {
	span := oteltrace.SpanFromContext(ctx)
	// searched reports the search as done once, however many of the
	// speculative searches below finish. It calls the caller's callback, not
	// itself: a sync.Once whose function calls Do again deadlocks.
	var searchedOnce sync.Once
	searched := func() {
		if onSearched != nil {
			searchedOnce.Do(onSearched)
		}
	}
	last := hist.last()

	if plan.followUp == followUpReformat && last != nil && len(last.Sources) > 0 {
		if prev := reusedSources(ctx, hist.Reader, userID, scope, last.Sources); len(prev) > 0 {
			span.SetAttributes(attribute.String("rag.retrieval.strategy", "reuse"))
			searched()
			return retrieval{sources: prev, reused: true, strategy: "reuse", metrics: &pipelineMetrics{}}, nil
		}
	}

	shape := shapeFor(plan.intent)
	filter := scope.Filter()
	filtered := false
	if !plan.filter.empty() {
		// Embed the queries while the filter is looked up: the search then
		// finds them in the request's cache (embedQueries).
		go func() { _, _ = embedQueries(ctx, plan.queries) }()
		ids, truncated, err := db.FilterDocumentsByMetadata(userID, plan.filter.Authors, plan.filter.YearFrom, plan.filter.YearTo)
		switch {
		case err != nil:
			logging.Ctx(ctx).Warnf("[retrieval] metadata filter failed (searching without it): %v", err)
		case len(ids) == 0:
			// The question names an author or year no paper matches: the
			// planner may have misread a method name, or the library has
			// none. Search without it; the answer prompt still attributes
			// every claim, so a mismatch shows.
			span.SetAttributes(attribute.Bool("rag.filter.unmatched", true))
		case truncated:
			// Too broad to narrow anything; not worth a long filter.
			span.SetAttributes(attribute.Bool("rag.filter.too_broad", true))
		default:
			filter.Within = ids
			filtered = true
			span.SetAttributes(attribute.Int("rag.filter.docs", len(ids)))
		}
	}

	var focus []string
	if last != nil && (plan.followUp == followUpDrillDown || plan.followUp == followUpElaborate) {
		focus = last.focusDocIDs()
		if ids := hist.About.docIDs(); len(ids) > 0 {
			// The reader pointed at something of these papers.
			if plan.followUp == followUpDrillDown {
				focus = ids
			} else {
				focus = mergeIDs(ids, focus)
			}
		}
	}
	if plan.intent == intentListPapers {
		if ids := listFocusDocs(ctx, userID, plan.searchQuery); len(ids) > 0 {
			focus = mergeIDs(focus, ids)
			plan.leadDocs = ids
			span.SetAttributes(attribute.Int("rag.list.lexical_docs", len(ids)))
		}
	}

	// The scope search, narrowed by the metadata filter when there is one.
	// A filtered search that finds nothing falls back to the unfiltered one;
	// both run at once, and the unfiltered one is cancelled as soon as the
	// filtered one is found to hold evidence.
	usedFilter := filtered
	scopeSearch := func(ctx context.Context) (retrieval, error) {
		unfiltered := filter
		unfiltered.Within = nil
		plain := func(ctx context.Context) (retrieval, error) {
			return retrieveScope(ctx, plan, userID, unfiltered, shape, focus, searched)
		}
		if !filtered {
			return plain(ctx)
		}
		r, fellBack, err := speculate(ctx, func(ctx context.Context) (retrieval, error) {
			return retrieveScope(ctx, plan, userID, filter, shape, focus, searched)
		}, plain)
		if fellBack {
			// The named author's or year's papers hold nothing on the question.
			span.SetAttributes(attribute.Bool("rag.filter.fallback", true))
			usedFilter = false
		}
		return r, err
	}

	var r retrieval
	var err error
	drill, drillOK := filter, false
	if plan.followUp == followUpDrillDown && len(focus) > 0 {
		drill, drillOK = withinFocus(filter, focus)
	}
	if drillOK {
		// A drill-down searches the papers under discussion first, and the
		// whole scope when they hold nothing on it: both at once.
		var fellBack bool
		r, fellBack, err = speculate(ctx, func(ctx context.Context) (retrieval, error) {
			r, err := searchAndRerank(ctx, plan.queries, plan.searchQuery, userID, drill, shape, searchOptions{}, true, searched)
			if err != nil {
				logging.Ctx(ctx).Warnf("[retrieval] drill-down search failed (searching the scope): %v", err)
			}
			return r, err
		}, scopeSearch)
		if err != nil {
			return retrieval{}, err
		}
		if !fellBack {
			r.strategy = "drill_down"
			span.SetAttributes(attribute.String("rag.retrieval.strategy", r.strategy))
			return r, nil
		}
		span.SetAttributes(attribute.Bool("rag.retrieval.drill_down_fallback", true))
	} else if r, err = scopeSearch(ctx); err != nil {
		return retrieval{}, err
	}
	if len(focus) > 0 {
		r.strategy += "+focus"
	}
	if usedFilter {
		r.strategy += "+filter"
	}
	span.SetAttributes(attribute.String("rag.retrieval.strategy", r.strategy))
	return r, nil
}

// speculate runs a search and its fallback at once and returns the search's
// result when it holds evidence, or else the fallback's, so a fallback costs
// no extra wait. The fallback is cancelled as soon as it is not needed.
func speculate(ctx context.Context, primary, fallback func(context.Context) (retrieval, error)) (r retrieval, fellBack bool, err error) {
	fctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type result struct {
		r   retrieval
		err error
	}
	fb := make(chan result, 1)
	go func() {
		r, err := fallback(fctx)
		fb <- result{r, err}
	}()
	r, err = primary(ctx)
	if err == nil && assessEvidence(r.sources, r.degraded) != evidenceNone {
		return r, false, nil
	}
	select {
	case f := <-fb:
		return f.r, true, f.err
	case <-ctx.Done():
		return retrieval{}, true, ctx.Err()
	}
}

// retrieveScope searches the whole (possibly metadata-filtered) scope.
func retrieveScope(ctx context.Context, plan queryPlan, userID string, filter rag.CollectionFilter, shape retrievalShape, focus []string, searched func()) (retrieval, error) {
	opts := searchOptions{candidates: shape.candidates, perDocCap: shape.candidatePerDoc, focusDocIDs: focus, leadDocIDs: plan.leadDocs}
	if plan.intent == intentCompare && len(plan.compareTargets) >= 2 {
		return retrieveCompare(ctx, plan, userID, filter, shape, opts, searched)
	}
	r, err := searchAndRerank(ctx, plan.queries, plan.searchQuery, userID, filter, shape, opts, true, searched)
	if err != nil {
		return retrieval{}, err
	}
	r.strategy = "standard"
	if shape.candidatePerDoc > 0 {
		r.strategy = "breadth"
	}
	return r, nil
}

// searchAndRerank is one search → rerank → diversify pass. The reranker
// scores against rerankQuery, the natural-language question, not a keyword
// variant: it is a cross-encoder trained on question/passage pairs, and a bag
// of keywords both ranks worse and depresses the scores the gates read.
// diversify applies shape.perDoc; callers that merge several passes do that
// themselves.
func searchAndRerank(ctx context.Context, queries []string, rerankQuery, userID string, filter rag.CollectionFilter, shape retrievalShape, opts searchOptions, diversify bool, searched func()) (retrieval, error) {
	metrics := &pipelineMetrics{}
	if opts.candidates == 0 {
		opts.candidates = shape.candidates
	}
	candidates, err := multiQuerySearchFiltered(ctx, queries, userID, filter, opts, metrics)
	if err != nil {
		return retrieval{}, fmt.Errorf("vector search: %w", err)
	}
	if searched != nil {
		searched()
	}
	headroom := shape.topK
	if shape.rerankHeadroom > 0 {
		headroom = shape.rerankHeadroom
	}
	sources, degraded, err := rerankSources(ctx, rerankQuery, candidates, shape.topK, headroom, metrics)
	if err != nil {
		return retrieval{}, fmt.Errorf("rerank: %w", err)
	}
	sources = demoteNoiseSections(sources, rerankQuery)
	if diversify {
		if shape.docsFirst {
			sources = diversifyDocsFirst(sources, shape.topK, shape.perDoc)
		} else {
			sources = diversifyTopK(sources, shape.topK, shape.perDoc)
		}
	}
	return retrieval{sources: sources, degraded: degraded, metrics: metrics}, nil
}

// compareTargetCandidates is the candidate pool searched for each compared
// item: one variant per item, so a smaller pool than a full search.
const compareTargetCandidates = 40

// retrieveCompare retrieves a comparison side by side. Each compared item is
// searched and reranked against its own query and guaranteed a share of the
// context; the question as a whole is searched as usual and fills the rest.
// Without this the side the corpus says more about crowds out the other, and
// the answer compares one item against an absence.
func retrieveCompare(ctx context.Context, plan queryPlan, userID string, filter rag.CollectionFilter, shape retrievalShape, opts searchOptions, searched func()) (retrieval, error) {
	targets := plan.compareTargets
	quota := shape.topK / (len(targets) + 1)
	if quota < 2 {
		quota = 2
	}
	targetShape := retrievalShape{topK: quota, perDoc: shape.perDoc, candidates: compareTargetCandidates}

	perTarget := make([]retrieval, len(targets))
	var main retrieval
	g, gCtx := errgroup.WithContext(ctx)
	for i, t := range targets {
		g.Go(func() error {
			topts := searchOptions{candidates: compareTargetCandidates, focusDocIDs: opts.focusDocIDs}
			r, err := searchAndRerank(gCtx, []string{t}, t, userID, filter, targetShape, topts, true, searched)
			if err != nil {
				// One side missing is better than no answer: the main
				// search below still covers the question as a whole.
				logging.Ctx(ctx).Warnf("[retrieval] compare target %d failed (continuing): %v", i+1, err)
				return nil
			}
			perTarget[i] = r
			return nil
		})
	}
	g.Go(func() error {
		r, err := searchAndRerank(gCtx, plan.queries, plan.searchQuery, userID, filter, shape, opts, true, searched)
		if err != nil {
			return err
		}
		main = r
		return nil
	})
	if err := g.Wait(); err != nil {
		return retrieval{}, err
	}

	lists := make([][]Source, len(perTarget))
	degraded := main.degraded
	for i, r := range perTarget {
		lists[i] = r.sources
		degraded = degraded || r.degraded
	}
	sources := mergeWithQuotas(lists, main.sources, quota, shape.topK)
	oteltrace.SpanFromContext(ctx).SetAttributes(
		attribute.Int("rag.compare.targets", len(targets)),
		attribute.Int("rag.compare.quota", quota),
	)
	return retrieval{sources: sources, degraded: degraded, strategy: "compare", metrics: main.metrics}, nil
}

// mergeWithQuotas interleaves the per-item lists, up to quota passages from
// each, then fills from fill (the whole-question search) up to topK. A
// passage is kept once, at its first position.
func mergeWithQuotas(lists [][]Source, fill []Source, quota, topK int) []Source {
	seen := make(map[string]bool)
	var out []Source
	add := func(s Source) bool {
		key := s.DocID + ":" + strconv.Itoa(s.ChunkIndex)
		if seen[key] || len(out) >= topK {
			return false
		}
		seen[key] = true
		out = append(out, s)
		return true
	}
	taken := make([]int, len(lists))
	next := make([]int, len(lists))
	for progressed := true; progressed; {
		progressed = false
		for i, l := range lists {
			for taken[i] < quota && next[i] < len(l) {
				s := l[next[i]]
				next[i]++
				if add(s) {
					taken[i]++
					progressed = true
					break
				}
			}
		}
	}
	for _, s := range fill {
		add(s)
	}
	return out
}

// closestPapersNote lists the papers retrieval came closest with, for a
// refusal: the reader sees where the library stands on the question instead
// of a dead end. Titles only, from the reader's own library.
func closestPapersNote(sources []Source, limit int) string {
	seen := make(map[string]bool)
	var titles []string
	for _, s := range sources {
		if s.DocID == "" || seen[s.DocID] || strings.TrimSpace(s.Text) == "" {
			continue
		}
		seen[s.DocID] = true
		title := strings.TrimSpace(s.Description)
		if title == "" {
			title = strings.TrimSpace(s.FileName)
		}
		if title == "" {
			continue
		}
		titles = append(titles, title)
		if len(titles) == limit {
			break
		}
	}
	if len(titles) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("The closest papers in your library were:\n")
	for _, t := range titles {
		fmt.Fprintf(&b, "\n- %s", escapeMarkdownLine(t))
	}
	return b.String()
}

// escapeMarkdownLine keeps a title from being read as markdown structure.
func escapeMarkdownLine(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	return strings.NewReplacer("\\", "\\\\", "*", "\\*", "_", "\\_", "[", "\\[", "]", "\\]", "`", "\\`", "<", "&lt;", ">", "&gt;").Replace(s)
}

// insufficientEvidenceResponse is the refusal when retrieval found nothing to
// answer from, naming the closest papers when there were any.
func insufficientEvidenceResponse(id, query, traceID string, sources []Source) *createResponse {
	resp := guardedResponse(id, query, traceID, RequestAllow)
	note := closestPapersNote(sources, 3)
	if note == "" {
		return resp
	}
	return cannedResponse(id, query, traceID, resp.Status,
		"I couldn't find enough support for this in your research library.",
		"The retrieved papers do not provide enough verified support for that request. Try naming a paper, collection, concept, method, or result to investigate.\n\n"+note)
}

// singleDocQueries is the search variants for chat-with-paper: the plan's
// variants plus, for a comparison within the paper, one per compared item.
func singleDocQueries(plan queryPlan) []string {
	queries := append([]string(nil), plan.queries...)
	return append(queries, plan.compareTargets...)
}

// reusedSingleDocSources returns the previous answer's passages from docID
// when the plan reads the question as a reformat, else nil.
func reusedSingleDocSources(ctx context.Context, plan queryPlan, hist answerHistory, userID, docID string) []Source {
	last := hist.last()
	if plan.followUp != followUpReformat || last == nil {
		return nil
	}
	var fromDoc []Source
	for _, s := range last.Sources {
		if s.DocID == docID {
			fromDoc = append(fromDoc, s)
		}
	}
	if len(fromDoc) == 0 {
		return nil
	}
	return reusedSources(ctx, hist.Reader, userID, CollectionScope{DocIDs: []string{docID}}, fromDoc)
}
