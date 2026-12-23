package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/Jumpst3r/amberglow/backend/aiprovider"
	"github.com/Jumpst3r/amberglow/backend/ext"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	oteltrace "go.opentelemetry.io/otel/trace"
	"golang.org/x/sync/errgroup"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/llm"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/rag"
	"github.com/Jumpst3r/amberglow/backend/rerank"
	"github.com/Jumpst3r/amberglow/backend/tracing"
)

// crossQueryRRFK is the RRF rank-smoothing constant used for cross-query fusion.
// This is a mathematical constant for the RRF algorithm and is not configurable.
const crossQueryRRFK = 60

func absDiff(a, b float32) float32 {
	if a > b {
		return a - b
	}
	return b - a
}

// pipelineMetrics is populated as a pipeline run progresses and persisted at the
// end via db.InsertRAGQueryMetric.
type pipelineMetrics struct {
	NumCandidates              int
	TextDenseScores            []float64
	HeadingDenseScores         []float64
	TextSparseScores           []float64
	HeadingSparseScores        []float64
	CrossQueryRRFScores        []float64
	RRFTop1Key                 string
	RerankInputCount           int
	RerankOutputCount          int
	RerankScores               []float64
	RerankTop1Key              string
	DroppedBelowThresholdCount int
}

// diversifyTopK enforces a soft per-document cap on the reranked results:
// each doc may exceed maxPerDoc only when
// the next candidate's rerank score is within softDiversityScoreDelta of the
// last-accepted source from the same doc, and never beyond hardMaxPerDoc.
const (
	softDiversityScoreDelta = 0.05
	hardMaxPerDoc           = 5
)

func diversifyTopK(sources []Source, topK, maxPerDoc int) []Source {
	selected := make([]Source, 0, topK)
	docCount := map[string]int{}
	lastDocScore := map[string]float32{}
	for _, s := range sources {
		if len(selected) >= topK {
			break
		}
		count := docCount[s.DocID]
		if count >= hardMaxPerDoc {
			continue
		}
		if count >= maxPerDoc {
			// Allow exceeding the soft cap only when this candidate is nearly
			// as relevant as the last-accepted source from the same doc.
			prev, ok := lastDocScore[s.DocID]
			if !ok || prev-s.Score > softDiversityScoreDelta {
				continue
			}
		}
		selected = append(selected, s)
		docCount[s.DocID] = count + 1
		lastDocScore[s.DocID] = s.Score
	}
	return selected
}

// docsFirstScoreBand is how far below the top reranker score a paper's best
// passage may fall and still be guaranteed a slot by diversifyDocsFirst.
// On-topic papers score within about 0.1 of each other (0.83 to 0.93 is
// typical), so the band holds them all and leaves out papers that only touch
// on the question.
const docsFirstScoreBand = 0.15

// diversifyDocsFirst picks topK sources for a question answered by a list of
// papers. First each paper's best passage, in rank order, for every paper
// whose best passage is within docsFirstScoreBand of the top score; then the
// remaining slots in rank order under diversifyTopK's caps (soft maxPerDoc,
// softDiversityScoreDelta, hardMaxPerDoc). diversifyTopK alone lets a paper
// chain passage after passage while each is within the soft delta of its
// last, which on uniformly high scores crowds out a relevant paper ranked
// lower.
//
// The band's floor is raised to relevanceThreshold when the top score is on
// the reranker's scale (at or above it): a passage under the threshold is
// one rerankSources keeps only to fill the context, not one a paper should
// be listed for. Below it the scores are retrieval order (no reranker, or a
// degraded rerank) and only the band applies. The result keeps rank order.
func diversifyDocsFirst(sources []Source, topK, maxPerDoc int) []Source {
	if topK <= 0 || len(sources) == 0 {
		return []Source{}
	}
	top := sources[0].Score
	for _, s := range sources[1:] {
		if s.Score > top {
			top = s.Score
		}
	}
	floor := top - docsFirstScoreBand
	if top >= relevanceThreshold && floor < relevanceThreshold {
		floor = relevanceThreshold
	}
	take := make([]bool, len(sources))
	docCount := map[string]int{}
	lastDocScore := map[string]float32{}
	n := 0
	accept := func(i int) {
		take[i] = true
		docCount[sources[i].DocID]++
		lastDocScore[sources[i].DocID] = sources[i].Score
		n++
	}
	for i, s := range sources {
		if n >= topK {
			break
		}
		if docCount[s.DocID] == 0 && s.Score >= floor {
			accept(i)
		}
	}
	for i, s := range sources {
		if n >= topK {
			break
		}
		if take[i] {
			continue
		}
		count := docCount[s.DocID]
		if count >= hardMaxPerDoc {
			continue
		}
		if count >= maxPerDoc {
			prev, ok := lastDocScore[s.DocID]
			if !ok || prev-s.Score > softDiversityScoreDelta {
				continue
			}
		}
		accept(i)
	}
	out := make([]Source, 0, n)
	for i, s := range sources {
		if take[i] {
			out = append(out, s)
		}
	}
	return out
}

// truncateRunes returns at most maxRunes runes of s. Slicing by byte would cut
// a multi-byte rune in half and put invalid UTF-8 on the wire.
func truncateRunes(s string, maxRunes int) string {
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[:maxRunes])
}

// truncateSummary returns at most maxWords words from the summary.
func truncateSummary(summary string, maxWords int) string {
	words := strings.Fields(summary)
	if len(words) <= maxWords {
		return summary
	}
	return strings.Join(words[:maxWords], " ") + "…"
}

// MarkdownAnswer is the flexible answer format: free-form markdown with inline citations.
// Citations use the syntax [^N|verbatim quote] where N is a 1-based source index.
type MarkdownAnswer struct {
	TLDR     string `json:"tldr"`
	Markdown string `json:"markdown"`
}

// CitedAnswer is the structured output format with inline {cite:N} markers in markdown
// and citation data in per-part references arrays.
type CitedAnswer struct {
	TLDR  string       `json:"tldr"`
	Parts []AnswerPart `json:"parts"`
	// Suggestions are questions the reader can ask next with a click: what
	// they may have meant, on a reply that asks for clarification or finds
	// too little evidence (suggestions.go), and what follows from an answer
	// (next_questions.go). The answer model never writes them
	// (citedAnswerSchema).
	Suggestions []AnswerSuggestion `json:"suggestions,omitempty"`
	// NotStated is what the question asks for that the sources do not state,
	// as the model reported it. It never leaves the server: settleNotStated
	// takes it off the answer that is shown and saved.
	NotStated *notStated `json:"not_stated,omitempty"`
	// uncitedDropped is set when grounding removed uncited text.
	uncitedDropped bool
}

// AnswerPart is a paragraph or logical unit of the answer with its own references.
type AnswerPart struct {
	Markdown   string            `json:"markdown"`
	References []AnswerReference `json:"references"`
	// Figures are the figures and tables shown below the part, as 1-based
	// source numbers (figures.go).
	Figures []int `json:"figures,omitempty"`
}

// AnswerReference is a citation within a part's references array.
type AnswerReference struct {
	SourceIndex int    `json:"source_index"`
	Quote       string `json:"quote"`
	// Page is the page the quote is printed on, set when verification
	// finds it (quotePage): the cited passage's page, or its neighbour's
	// when the quote was copied from the text around it. The model never
	// writes it (citedAnswerSchema); 0 means the source's own page, as in
	// answers saved before it was set.
	Page int `json:"page,omitempty"`
}

// citedAnswerSchema is the JSON schema for the model's strict structured output.
var citedAnswerSchema = json.RawMessage(`{
  "type": "json_schema",
  "json_schema": {
    "name": "cited_answer",
    "strict": true,
    "schema": {
      "type": "object",
      "properties": {
        "tldr": { "type": "string" },
        "parts": {
          "type": "array",
          "items": {
            "type": "object",
            "properties": {
              "markdown": { "type": "string" },
              "references": {
                "type": "array",
                "items": {
                  "type": "object",
                  "properties": {
                    "source_index": { "type": "integer" },
                    "quote": { "type": "string" }
                  },
                  "required": ["source_index", "quote"],
                  "additionalProperties": false
                }
              }
            },
            "required": ["markdown", "references"],
            "additionalProperties": false
          }
        },
        "not_stated": {
          "type": "object",
          "properties": {
            "scope": { "type": "string", "enum": ["none", "part", "all"] },
            "what": { "type": "string" }
          },
          "required": ["scope", "what"],
          "additionalProperties": false
        }
      },
      "required": ["tldr", "parts", "not_stated"],
      "additionalProperties": false
    }
  }
}`)

// CitationRe matches inline citation markers: [^N|verbatim quote].
// Tolerates optional spaces around the pipe. Uses non-greedy .*? so
// embedded brackets in quotes still match the nearest closing "]".
var CitationRe = regexp.MustCompile(`\[\^(\d+)\s*\|\s*(.*?)\]`)

// RunPipeline executes the full RAG query pipeline with tracing. When
// selfCritique is true, the draft answer is reviewed against the sources and
// revised if needed (runCritiqueLoop).
func RunPipeline(ctx context.Context, id, query, userID string, scope CollectionScope, hist answerHistory, selfCritique bool) (*createResponse, error) {
	tracer := tracing.Tracer()
	started := time.Now()

	ctx, rootSpan := tracer.Start(ctx, "rag.pipeline")
	ctx = tracing.WithRAGDetailSampling(ctx)
	ctx = withEmbedCache(withOverviewCache(ctx))
	defer func() {
		rootSpan.End()
	}()
	rootSpan.SetAttributes(conversationAttrs(ctx, id)...)
	rootSpan.SetAttributes(
		attribute.String("gen_ai.operation.name", "chat"),
		tracing.LLMContentAttr(ctx, "gen_ai.prompt", query),
		attribute.Bool("rag.self_critique", selfCritique),
	)

	// Compute the LangSmith trace UUID early so it's available for feedback.
	traceUUID := langsmithRunID(ctx, rootSpan)

	// Route the user's original request, overlapping rewrite and search.
	// User-controlled history or a contextualizer rewrite must not authorize a
	// general-purpose answer.
	decisionCh := routeRequestAsync(ctx, query, routeScope{Collection: !scope.Empty(), Papers: len(scope.DocIDs) > 0, FollowUp: hist.isFollowUp(), About: hist.About != nil})

	// 0-1. Plan the query (follow-up reading, intent, filters, variants).
	plan := planQueries(ctx, id, query, hist, scope.PromptContext())
	hist.Standalone, hist.FollowUp = plan.standalone, plan.followUp
	settleAbout(ctx, &hist, userID, scope)
	ctx = withAnswerEffort(ctx, effortFor(plan.intent))
	rewrittenQueries := plan.queries
	primaryRewritten := rewrittenQueries[0]

	// 3. Retrieval, reranking and diversification, shaped by the plan.
	ret, err := retrieveMultiDoc(ctx, plan, hist, userID, scope, nil)
	if err != nil {
		logging.Ctx(ctx).Errorf("[conversation %s] retrieval error: %v", id, err)
		rootSpan.SetStatus(codes.Error, err.Error())
		return nil, err
	}
	sources := ret.sources
	if !ret.reused {
		persistRAGMetrics(ret.metrics, userID, id, "multi_doc")
	}

	evidence := evidenceStrong
	var first firstSearch
	if !ret.reused {
		evidence = hist.evidence(assessEvidence(sources, ret.degraded))
		first = firstSearchOf(sources, ret.degraded)
	}
	if reply := policyReply(ctx, rootSpan, id, query, traceUUID, <-decisionCh, first, sources); reply != nil {
		return reply, nil
	}
	if a, ok := first.scoreAttr(); ok {
		// One search, no research: the first search is the last.
		rootSpan.SetAttributes(a)
	}
	statsFrom(ctx).recordFirstSearch(first)
	rootSpan.SetAttributes(
		attribute.Bool("rag.evidence_sufficient", evidence != evidenceNone),
		attribute.String("rag.evidence", evidence.String()),
	)
	rootSpan.SetAttributes(evidenceScoreAttrs(sources, ret.degraded)...)
	if evidence == evidenceNone {
		return withSuggestions(ctx, insufficientEvidenceResponse(id, query, traceUUID, sources), query, sources), nil
	}
	// A follow-up about the previous answer keeps the passages it cited,
	// whatever the new search chose (history.go, Carried passages).
	sources = withAboutSources(hist, sources)
	sources = withCarriedSources(ctx, &hist, userID, scope, sources)
	sources = attachFigures(ctx, figureQuestion(query, hist), sources, false)
	guidance := answerGuidance(plan.intent, evidence == evidenceWeak)
	if hasExternal(sources) {
		// Carried over from a research-mode turn.
		guidance = append(guidance, externalSourcesAppendix)
	}

	// 3c. Fetch document overviews (biblio + abstract) for the sources to
	// enrich answer context with attributable paper-level signal.
	docIDs := make([]string, 0, len(sources))
	seen := make(map[string]bool)
	for _, s := range sources {
		if !seen[s.DocID] {
			docIDs = append(docIDs, s.DocID)
			seen[s.DocID] = true
		}
	}
	overviewMap, err := documentOverviews(ctx, docIDs)
	if err != nil {
		logging.Ctx(ctx).Warnf("[conversation %s] failed to fetch doc overviews (continuing without): %v", id, err)
		overviewMap = nil
	}
	// Paper relation labels for a list or survey question (relations.go):
	// the answer waits for them only so long, and labels that come later
	// still reach the final pass.
	relations := startPaperRelations(ctx, started, hist.resolvedQuery(query), plan.intent, sources, overviewMap, ret.degraded)
	defer relations.stop()
	guidance = append(guidance, relations.forAnswer().guidance(plan.intent)...)

	// 4. Answer generation (structured output with citations). Self-critique
	// may retrieve additional chunks mid-loop, so it returns the final source
	// list alongside the answer.
	citedAnswer, sources, err := generateAnswer(ctx, query, hist, userID, scope, sources, overviewMap, selfCritique, guidance)
	if err != nil {
		if errors.Is(err, errAnswerNotGrounded) {
			return unansweredReply(ctx, rootSpan, id, query, traceUUID, hist.resolvedQuery(query), basisLibrary, first, err), nil
		}
		logging.Ctx(ctx).Errorf("[conversation %s] answer generation error: %v", id, err)
		rootSpan.SetStatus(codes.Error, err.Error())
		return nil, fmt.Errorf("answer generation: %w", err)
	}
	// The final pass: provenance, the claim–quote support check and the
	// summary check (integrity.go).
	next := startNextQuestions(ctx, query, hist, citedAnswer, sources)
	citedAnswer = finalizeAnswer(ctx, hist.resolvedQuery(query), citedAnswer, sources, overviewMap, relations.forIntegrity())
	citedAnswer = settleNotStated(citedAnswer, basisLibrary, query, hist.resolvedQuery(query))
	citedAnswer = next.addTo(ctx, citedAnswer)

	answerJSON, err := json.Marshal(citedAnswer)
	if err != nil {
		logging.Ctx(ctx).Errorf("[conversation %s] failed to marshal cited answer: %v", id, err)
		rootSpan.SetStatus(codes.Error, err.Error())
		return nil, fmt.Errorf("marshal cited answer: %w", err)
	}

	rootSpan.SetAttributes(
		tracing.LLMContentAttr(ctx, "gen_ai.completion", string(answerJSON)),
		tracing.SensitiveAttr(ctx, "rag.rewritten_queries", strings.Join(rewrittenQueries, "\n")),
	)
	rootSpan.SetStatus(codes.Ok, "")

	return &createResponse{
		ID:               id,
		Query:            query,
		Status:           "grounded",
		RewrittenQuery:   primaryRewritten,
		StructuredAnswer: string(answerJSON),
		Sources:          sources,
		TraceID:          traceUUID,
	}, nil
}

// langsmithRunID is the LangSmith run id of the answer traced by root, which
// is how a later rating finds it; "" when the answer was not exported (an
// account involved is not an admin, see tracing.ExportAllowed), so no
// rating is sent for it either. LangSmith derives run ids from OTel span ids
// (8 bytes), zero-padding the upper 8 bytes to form a UUID:
// 00000000-0000-0000-{span_id[0:4]}-{span_id[4:12]}.
func langsmithRunID(ctx context.Context, root oteltrace.Span) string {
	sc := root.SpanContext()
	if !tracing.ExportAllowed(ctx) || !sc.IsValid() {
		return ""
	}
	spanHex := sc.SpanID().String()
	return fmt.Sprintf("00000000-0000-0000-%s-%s", spanHex[0:4], spanHex[4:16])
}

// rewriteQuery returns numQueryVariants distinct search queries derived from the user's
// natural-language question. Each variant targets a different angle to maximise recall
// across the corpus of computer science academic papers.
// docContext may contain document-level metadata (abstract, summary, collection) to help
// ground the query variants when chatting with a specific paper or collection.
func rewriteQuery(ctx context.Context, query, docContext string) ([]string, error) {
	tracer := tracing.Tracer()
	ctx, span := tracer.Start(ctx, "prompt.rewrite",
		traceAttrs("chat", "query_rewrite"))
	defer span.End()
	// Search cannot start until the rewrite returns, so a slow light-model
	// call holds up the whole answer. Past the deadline the caller searches
	// with the question as asked (every caller already falls back on error).
	ctx, cancel := context.WithTimeout(ctx, rewriteDeadline)
	defer cancel()

	userContent := query
	if docContext != "" {
		userContent = "Document context:\n" + docContext + "\n\nUser question: " + query
	}

	// rewriteQueryPrompt hard-codes its own example count, so restate
	// numQueryVariants here — otherwise changing it has no effect.
	systemContent := rewriteQueryPrompt + fmt.Sprintf(
		"\n\nProduce exactly %d numbered queries. Output nothing else — no preamble, no trailing commentary.", numQueryVariants)

	messages := []llm.Message{
		{Role: "system", Content: systemContent},
		{Role: "user", Content: userContent},
	}

	span.SetAttributes(tracing.LLMContentAttr(ctx, "gen_ai.prompt", formatMessages(messages)))
	response, _, err := llm.ChatCompletionWithModel(ctx, messages, rewriteQueryModel,
		llm.WithReasoningEffort(querySetupReasoningEffort))
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			span.SetAttributes(attribute.Bool("rag.rewrite.timed_out", true))
		}
		span.SetStatus(codes.Error, err.Error())
		return nil, err
	}
	response = strings.TrimSpace(response)
	span.SetAttributes(tracing.LLMContentAttr(ctx, "gen_ai.completion", response))

	queries := parseNumberedList(response)
	if len(queries) == 0 {
		// Fallback: treat entire response as a single query.
		queries = []string{strings.TrimSpace(response)}
	}
	if len(queries) > numQueryVariants {
		queries = queries[:numQueryVariants]
	}
	// Never let a degenerate rewrite (empty response, prompt echo stripped to
	// nothing) reach retrieval: the caller uses queries[0] as the primary.
	if strings.TrimSpace(queries[0]) == "" {
		queries = []string{query}
	}

	for i, q := range queries {
		span.SetAttributes(attribute.String(fmt.Sprintf("rag.query_variant[%d]", i+1), q))
	}

	return queries, nil
}

// parseNumberedList extracts items from a numbered list like "1. foo\n2. bar".
//
// When the response contains any numbered line, ONLY numbered lines are
// returned: a chatty model that opens with "Here are three queries:" or closes
// with "Let me know if..." would otherwise contribute that prose as a search
// variant — and, because callers use the first variant as the primary query for
// both embedding and reranking, a leading preamble line would silently steer
// the entire retrieval. Responses with no numbering at all fall back to
// returning every non-empty line.
func parseNumberedList(s string) []string {
	var numbered, plain []string
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if stripped, ok := stripListMarker(line); ok {
			if stripped != "" {
				numbered = append(numbered, stripped)
			}
			continue
		}
		plain = append(plain, line)
	}
	if len(numbered) > 0 {
		return numbered
	}
	return plain
}

// stripListMarker removes a leading "N." / "N)" ordinal (1–2 digits) from a
// line, reporting whether the line carried one.
func stripListMarker(line string) (string, bool) {
	if len(line) >= 2 && line[0] >= '1' && line[0] <= '9' {
		if line[1] == '.' || line[1] == ')' {
			return strings.TrimSpace(line[2:]), true
		}
		if len(line) >= 3 && line[1] >= '0' && line[1] <= '9' && (line[2] == '.' || line[2] == ')') {
			return strings.TrimSpace(line[3:]), true
		}
	}
	return line, false
}

// multiQuerySearch embeds all query variants in a single batch call, runs independent
// retrieval for each variant (each with its own LangSmith span and per-chunk child spans),
// then applies cross-query Reciprocal Rank Fusion to merge and re-rank the candidate pools
// before returning the global top-K chunks.
func multiQuerySearch(ctx context.Context, queries []string, userID string, scope CollectionScope, metrics *pipelineMetrics) ([]Source, error) {
	return multiQuerySearchFiltered(ctx, queries, userID, scope.Filter(), searchOptions{}, metrics)
}

// searchOptions adjusts multiQuerySearchFiltered for the question at hand.
// The zero value is the default lookup search.
type searchOptions struct {
	// candidates caps the fused candidate set handed to the reranker;
	// 0 means rerankCandidates.
	candidates int
	// perDocCap, when > 0, caps how many of those candidates one paper may
	// supply, so a breadth question reaches the reranker with many papers
	// rather than the best few papers' every chunk.
	perDocCap int
	// focusDocIDs are papers the conversation has been about. Each variant
	// is also searched within them and the results join the fusion as extra
	// ranked lists, so their passages rank higher without shutting the rest
	// of the scope out.
	focusDocIDs []string
	// leadDocIDs are papers whose opening chunks (abstract, introduction)
	// join the candidates whatever the search found in them: for a "which
	// papers" question, the papers that name the question's terms in their
	// title or abstract (listFocusDocs). The passage that says what a paper
	// does is then there to be cited.
	leadDocIDs []string
}

// withinFocus narrows filter to focus, keeping any narrowing it already has.
// ok is false when nothing would be left to search.
func withinFocus(filter rag.CollectionFilter, focus []string) (_ rag.CollectionFilter, ok bool) {
	if len(focus) == 0 {
		return filter, false
	}
	if len(filter.Within) == 0 {
		filter.Within = append([]string(nil), focus...)
		return filter, true
	}
	allowed := make(map[string]bool, len(filter.Within))
	for _, id := range filter.Within {
		allowed[id] = true
	}
	var both []string
	for _, id := range focus {
		if allowed[id] {
			both = append(both, id)
		}
	}
	filter.Within = both
	return filter, len(both) > 0
}

// multiQuerySearchFiltered is multiQuerySearch over an explicit retrieval
// filter, with the adjustments in opts.
func multiQuerySearchFiltered(ctx context.Context, queries []string, userID string, filter rag.CollectionFilter, opts searchOptions, metrics *pipelineMetrics) ([]Source, error) {
	tracer := tracing.Tracer()
	ctx, span := tracer.Start(ctx, "rag.multi_query_search")
	defer span.End()

	maxCandidates := opts.candidates
	if maxCandidates <= 0 {
		maxCandidates = rerankCandidates
	}
	focusFilter, hasFocus := withinFocus(filter, opts.focusDocIDs)

	// candidatesPerQuery sets the per-variant pool that feeds cross-query RRF:
	// with the default 3 variants, up to ~450 unique chunks before fusion.
	const candidatesPerQuery = 150
	// focusCandidatesPerQuery is the much smaller pool each focus search adds:
	// enough to lift the focus papers' best passages, too few for them to
	// fill the reranker's candidates and crowd out new material.
	const focusCandidatesPerQuery = 10

	span.SetAttributes(
		attribute.String("gen_ai.operation.name", "retrieval"),
		tracing.LLMContentAttr(ctx, "gen_ai.prompt", strings.Join(queries, "\n")),
		attribute.Int("rag.num_query_variants", len(queries)),
		attribute.Int("rag.candidates_per_query", candidatesPerQuery),
		attribute.Int("rag.top_k", maxCandidates),
		attribute.Int("rag.candidate_per_doc_cap", opts.perDocCap),
		attribute.Int("rag.focus_docs", len(opts.focusDocIDs)),
	)

	// Batch-embed all query variants in a single API call.
	embeddings, err := embedQueries(ctx, queries)
	if err != nil {
		span.SetStatus(codes.Error, err.Error())
		return nil, fmt.Errorf("embed queries: %w", err)
	}
	if len(embeddings) != len(queries) {
		return nil, fmt.Errorf("expected %d embeddings, got %d", len(queries), len(embeddings))
	}

	// Run retrieval for each query variant concurrently under its own child
	// span. With focus papers, each variant is searched a second time within
	// them; those lists follow the scope-wide ones in allLists.
	numLists := len(queries)
	if hasFocus {
		numLists *= 2
	}
	allLists := make([][]*rag.SearchResult, numLists)
	var mu sync.Mutex
	g, gCtx := errgroup.WithContext(ctx)
	if hasFocus {
		for i, emb := range embeddings {
			g.Go(func() error {
				results, err := rag.SearchChunks(gCtx, emb, queries[i], focusCandidatesPerQuery, userID, focusFilter)
				if err != nil {
					logging.Ctx(ctx).Warnf("[multi_query] focus variant[%d] search failed (continuing): %v", i+1, err)
					return nil
				}
				mu.Lock()
				allLists[len(queries)+i] = results
				mu.Unlock()
				return nil
			})
		}
	}
	for i, emb := range embeddings {
		g.Go(func() error {
			qCtx, qSpan := tracer.Start(gCtx, fmt.Sprintf("rag.query_variant[%d].retrieval", i+1))
			qSpan.SetAttributes(
				attribute.String("gen_ai.operation.name", "retrieval"),
				tracing.LLMContentAttr(ctx, "gen_ai.prompt", queries[i]),
				attribute.Int("rag.variant_index", i+1),
			)

			results, searchErr := rag.SearchChunks(qCtx, emb, queries[i], candidatesPerQuery, userID, filter)
			if searchErr != nil {
				qSpan.SetStatus(codes.Error, searchErr.Error())
				qSpan.End()
				logging.Ctx(ctx).Warnf("[multi_query] variant[%d] search failed (continuing): %v", i+1, searchErr)
				return nil // non-fatal: continue with other variants
			}

			// Source-level detail contains full passage text. It is useful for
			// retrieval debugging but expensive enough to sample separately
			// from the aggregate pipeline trace. One table on the variant's
			// span, not a span per result: a trace stays readable.
			if tracing.RAGDetailTracing(qCtx) {
				var tbl strings.Builder
				for j, r := range results {
					if j == traceDetailRows {
						fmt.Fprintf(&tbl, "… %d more\n", len(results)-j)
						break
					}
					fmt.Fprintf(&tbl, "%d. [%s | p.%d | §%s] text=%.4f heading=%.4f sparse=%.4f heading_sparse=%.4f fused_rrf=%.6f\n   %s\n",
						j+1, r.FileName, r.Page, r.SectionHeading,
						r.TextScore, r.HeadingScore, r.SparseScore, r.HeadingSparseScore, r.Score,
						traceSnippet(r.Text))
				}
				qSpan.SetAttributes(tracing.LLMContentAttr(ctx, "gen_ai.completion", tbl.String()))
			} else {
				// Only without the table: the same key would replace it.
				qSpan.SetAttributes(tracing.LLMContentAttr(ctx, "gen_ai.completion", fmt.Sprintf("%d candidates retrieved", len(results))))
			}
			qSpan.SetAttributes(attribute.Int("rag.results_count", len(results)))
			qSpan.End()

			mu.Lock()
			allLists[i] = results
			mu.Unlock()
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		span.SetStatus(codes.Error, err.Error())
		return nil, err
	}

	// Cross-query RRF: merge all per-variant ranked lists into a single ranking,
	// keyed by DocID:ChunkIndex. A chunk absent from a variant contributes 0
	// (no synthetic rank penalty), and per-variant raw fused scores are kept so
	// close ties can be broken with them.
	type chunkEntry struct {
		result    *rag.SearchResult
		ranks     []int     // 0 means absent; otherwise 1-based rank in that variant
		rawScores []float32 // per-variant fused-RRF score from SearchChunks; 0 if absent
		// bestText is the best text-vector cosine over the variants, the
		// passage's retrievalScore.
		bestText float32
	}
	chunkMap := make(map[string]*chunkEntry)
	var insertionOrder []string // preserve first-seen order for stable iteration

	for i, list := range allLists {
		for rank, r := range list {
			key := r.DocID + ":" + strconv.Itoa(r.ChunkIndex)
			entry, exists := chunkMap[key]
			if !exists {
				entry = &chunkEntry{
					result:    r,
					ranks:     make([]int, len(allLists)),
					rawScores: make([]float32, len(allLists)),
				}
				chunkMap[key] = entry
				insertionOrder = append(insertionOrder, key)
			}
			entry.ranks[i] = rank + 1
			entry.rawScores[i] = r.Score
			entry.bestText = max(entry.bestText, r.TextScore)
		}
	}

	type scoredChunk struct {
		key         string
		rrfScore    float32
		avgRawScore float32 // mean of per-variant fused-RRF scores (tiebreaker)
	}
	scoredList := make([]scoredChunk, 0, len(insertionOrder))
	for _, key := range insertionOrder {
		entry := chunkMap[key]
		var score float64
		var rawSum float32
		var rawN int
		for i, rank := range entry.ranks {
			if rank == 0 {
				continue
			}
			score += 1.0 / float64(crossQueryRRFK+rank)
			rawSum += entry.rawScores[i]
			rawN++
		}
		var avgRaw float32
		if rawN > 0 {
			avgRaw = rawSum / float32(rawN)
		}
		scoredList = append(scoredList, scoredChunk{key: key, rrfScore: float32(score), avgRawScore: avgRaw})
	}

	// Sort by RRF descending; when two scores are within 1% of each other,
	// fall back to the average per-variant raw fused-RRF score.
	sort.Slice(scoredList, func(i, j int) bool {
		a, b := scoredList[i].rrfScore, scoredList[j].rrfScore
		denom := a
		if b > denom {
			denom = b
		}
		if denom > 0 && float64(absDiff(a, b))/float64(denom) < 0.01 {
			return scoredList[i].avgRawScore > scoredList[j].avgRawScore
		}
		return a > b
	})
	keep := capCandidates(len(scoredList), maxCandidates, opts.perDocCap, func(i int) string {
		return chunkMap[scoredList[i].key].result.DocID
	})
	capped := make([]scoredChunk, len(keep))
	for i, k := range keep {
		capped[i] = scoredList[k]
	}
	scoredList = capped

	// SearchChunks returns only the fusion key for each candidate; load the
	// text and bibliographic payload for the survivors in one request.
	survivors := make([]*rag.SearchResult, len(scoredList))
	for i, sc := range scoredList {
		survivors[i] = chunkMap[sc.key].result
	}
	_, hSpan := tracer.Start(ctx, "rag.hydrate")
	hSpan.SetAttributes(attribute.Int("rag.hydrate.chunks", len(survivors)))
	hydrated, err := rag.HydrateSearchResults(ctx, survivors)
	hSpan.End()
	if err != nil {
		span.SetStatus(codes.Error, err.Error())
		return nil, err
	}
	present := make(map[*rag.SearchResult]bool, len(hydrated))
	for _, r := range hydrated {
		present[r] = true
	}
	kept := scoredList[:0]
	for _, sc := range scoredList {
		if present[chunkMap[sc.key].result] {
			kept = append(kept, sc)
		}
	}
	scoredList = kept

	sources := make([]Source, 0, len(scoredList))
	var fileNames []string
	var bestText float32
	for _, sc := range scoredList {
		r := chunkMap[sc.key].result
		src := sourceFromResult(r)
		src.Score = sc.rrfScore
		src.retrievalScore = chunkMap[sc.key].bestText
		bestText = max(bestText, src.retrievalScore)
		sources = append(sources, src)
		fileNames = append(fileNames, fmt.Sprintf("%s (p.%d, §%s, cross_rrf=%.6f)",
			r.FileName, r.Page, r.SectionHeading, sc.rrfScore))
	}

	span.SetAttributes(
		attribute.Int("rag.results_count", len(sources)),
		// The best candidate's text cosine, beside the rerank scores the
		// evidence gate reads, so the retrieval-scale lines it falls back on
		// (retrievalStrongEvidenceScore) can be recalibrated from traces.
		attribute.Float64("rag.retrieval.best_text_score", float64(bestText)),
		tracing.SensitiveAttr(ctx, "rag.sources", strings.Join(fileNames, ", ")),
		tracing.LLMContentAttr(ctx, "gen_ai.completion", strings.Join(fileNames, "\n")),
	)

	// Capture per-signal score samples for the top-10 chunks after RRF for telemetry.
	if metrics != nil {
		metrics.NumCandidates = len(sources)
		topN := 10
		if len(scoredList) < topN {
			topN = len(scoredList)
		}
		for i := 0; i < topN; i++ {
			r := chunkMap[scoredList[i].key].result
			metrics.TextDenseScores = append(metrics.TextDenseScores, float64(r.TextScore))
			metrics.HeadingDenseScores = append(metrics.HeadingDenseScores, float64(r.HeadingScore))
			metrics.TextSparseScores = append(metrics.TextSparseScores, float64(r.SparseScore))
			metrics.HeadingSparseScores = append(metrics.HeadingSparseScores, float64(r.HeadingSparseScore))
			metrics.CrossQueryRRFScores = append(metrics.CrossQueryRRFScores, float64(scoredList[i].rrfScore))
		}
		if len(scoredList) > 0 {
			r := chunkMap[scoredList[0].key].result
			metrics.RRFTop1Key = fmt.Sprintf("%s:%d:%s", r.DocID, r.Page, r.SectionHeading)
		}
	}

	if len(opts.leadDocIDs) > 0 {
		sources = appendLeadChunks(ctx, span, sources, userID, filter, opts.leadDocIDs)
	}
	span.SetAttributes(attribute.String("rag.sources.roles", roleCounts(sources)))
	return sources, nil
}

// leadChunksPerDoc is how many opening chunks of each lead paper join the
// candidates: enough to hold the abstract and the start of the introduction.
// leadChunkSpare more are read, so that a paper whose opening chunks include
// front matter (a title block, keywords, a reference-format block) still
// brings leadChunksPerDoc passages of its own text.
const (
	leadChunksPerDoc = 3
	leadChunkSpare   = 2
)

// appendLeadChunks adds the opening chunks of docIDs to the reranker's
// candidates, after the fused list and beyond its cap, skipping chunks
// already there. They carry no retrieval score; the reranker ranks them with
// the rest. A failed lookup leaves the candidates as they were.
func appendLeadChunks(ctx context.Context, span oteltrace.Span, sources []Source, userID string, filter rag.CollectionFilter, docIDs []string) []Source {
	lead, err := rag.FetchLeadChunks(ctx, userID, filter, docIDs, leadChunksPerDoc+leadChunkSpare)
	if err != nil {
		logging.Ctx(ctx).Warnf("[retrieval] lead chunks lookup failed (continuing without): %v", err)
		return sources
	}
	have := make(map[string]bool, len(sources))
	for _, s := range sources {
		have[neighborKey(s.DocID, s.ChunkIndex)] = true
	}
	var fresh []Source
	for _, r := range lead {
		if strings.TrimSpace(r.Text) == "" || have[neighborKey(r.DocID, r.ChunkIndex)] {
			continue
		}
		have[neighborKey(r.DocID, r.ChunkIndex)] = true
		fresh = append(fresh, sourceFromResult(r))
	}
	picked := preferOwnLeadChunks(fresh, leadChunksPerDoc)
	span.SetAttributes(attribute.Int("rag.lead_chunks", len(picked)))
	return append(sources, picked...)
}

// preferOwnLeadChunks keeps up to n of each paper's lead chunks (given in
// reading order, papers in order of first appearance), taking the paper's
// own text (body and related work) before front matter and bibliography.
// Those fill in only when the paper has fewer than n chunks of its own, so
// a paper with nothing else still reaches the reranker.
func preferOwnLeadChunks(lead []Source, n int) []Source {
	byDoc := make(map[string][]Source)
	var order []string
	for _, s := range lead {
		if _, seen := byDoc[s.DocID]; !seen {
			order = append(order, s.DocID)
		}
		byDoc[s.DocID] = append(byDoc[s.DocID], s)
	}
	out := make([]Source, 0, len(lead))
	for _, doc := range order {
		var own, other []Source
		for _, s := range byDoc[doc] {
			switch roleOf(s) {
			case RoleFrontMatter, RoleReferences:
				other = append(other, s)
			default:
				own = append(own, s)
			}
		}
		kept := append(own, other...)
		if len(kept) > n {
			kept = kept[:n]
		}
		// Back into reading order.
		sort.SliceStable(kept, func(i, j int) bool { return kept[i].ChunkIndex < kept[j].ChunkIndex })
		out = append(out, kept...)
	}
	return out
}

// capCandidates picks which of n ranked candidates to keep: at most limit,
// and at most perDoc from any one paper when perDoc > 0. It returns their
// indices in rank order; docAt names the paper of the i-th candidate.
func capCandidates(n, limit, perDoc int, docAt func(i int) string) []int {
	out := make([]int, 0, min(n, limit))
	perDocCount := make(map[string]int)
	for i := 0; i < n && len(out) < limit; i++ {
		if perDoc > 0 {
			doc := docAt(i)
			if perDocCount[doc] >= perDoc {
				continue
			}
			perDocCount[doc]++
		}
		out = append(out, i)
	}
	return out
}

// minKeptSourcesFloor is the absolute minimum number of sources the relevance
// threshold may leave standing, whatever the requested top-K.
const minKeptSourcesFloor = 2

// minKeptAfterThreshold returns how many sources the relevance filter must
// leave standing for a given top-K: half the requested context, never fewer
// than minKeptSourcesFloor and never more than topK itself. Keeping the floor
// proportional is what stops a query with uniformly low (but correctly ranked)
// reranker scores from being answered off two chunks.
func minKeptAfterThreshold(topK int) int {
	floor := topK / 2
	if floor < minKeptSourcesFloor {
		floor = minKeptSourcesFloor
	}
	if topK > 0 && floor > topK {
		floor = topK
	}
	return floor
}

// rerankSources sends the candidate sources to the reranker and returns
// the top topK results ordered by relevance. The step is traced as "rag.rerank"
// in LangSmith. Sources scoring below relevanceThreshold are dropped, but never
// below minKeptAfterThreshold(topK) — the filter trims a weak tail, it does not
// gate the whole context on absolute scores the reranker never calibrated. Pass
// extraHeadroom > 0 to request more candidates than topK so a downstream
// diversity filter has room to backfill (callers without diversity, like
// single-doc, can pass 0).
//
// If the reranker call itself fails (e.g. sustained rate-limiting, or a stall
// that its hedge and retry did not get past; see rerank.Rerank), rerankSources
// does not fail the query: it returns the
// candidates in their original retrieval (RRF) order, truncated to the requested
// size, and reports degraded=true so streaming callers can warn the user.
func rerankSources(ctx context.Context, query string, sources []Source, topK, extraHeadroom int, metrics *pipelineMetrics) (_ []Source, degraded bool, _ error) {
	tracer := tracing.Tracer()
	ctx, span := tracer.Start(ctx, "rag.rerank")
	defer span.End()

	span.SetAttributes(
		attribute.String("gen_ai.operation.name", "rerank"),
		attribute.String("gen_ai.system", "cohere"),
		attribute.String("gen_ai.request.model", rerank.Model()),
		tracing.LLMContentAttr(ctx, "gen_ai.prompt", query),
		attribute.Int("rag.rerank.input_count", len(sources)),
		attribute.Int("rag.rerank.top_k", topK),
	)

	rerankRequestTopK := topK + extraHeadroom
	if rerankRequestTopK <= 0 {
		rerankRequestTopK = topK
	}

	// Nothing retrieved (an empty scope, a trashed document): there is nothing
	// to order, and the rerank API rejects an empty document list with a 400 that
	// would otherwise be logged as a degraded rerank.
	if len(sources) == 0 {
		if metrics != nil {
			metrics.RerankInputCount = 0
			metrics.RerankOutputCount = 0
		}
		return []Source{}, false, nil
	}

	// No reranker on this install: retrieval (RRF) order stands. Its scores
	// are on another scale than a reranker's, so the relevance trim below
	// does not apply either. This is a setting, not a failure: not degraded.
	if !rerank.Configured() {
		kept := sources
		if len(kept) > rerankRequestTopK {
			kept = kept[:rerankRequestTopK]
		}
		if metrics != nil {
			metrics.RerankInputCount = len(sources)
			metrics.RerankOutputCount = len(kept)
		}
		span.SetAttributes(attribute.Bool("rag.rerank.skipped", true))
		return kept, false, nil
	}

	// Fetch a per-document overview so the reranker sees what the surrounding
	// paper is about, not just the chunk.
	docIDs := make([]string, 0, len(sources))
	seenDoc := make(map[string]bool, len(sources))
	for _, s := range sources {
		if !seenDoc[s.DocID] {
			seenDoc[s.DocID] = true
			docIDs = append(docIDs, s.DocID)
		}
	}
	overviews, ovErr := documentOverviews(ctx, docIDs)
	if ovErr != nil {
		logging.Ctx(ctx).Warnf("[rerank] doc overview lookup failed (continuing without): %v", ovErr)
		overviews = nil
	}

	documents := make([]string, len(sources))
	for i, s := range sources {
		var docPrefix string
		if ov, ok := overviews[s.DocID]; ok {
			docPrefix = "Doc: " + ov.Description
			if ov.Summary != "" {
				docPrefix += " — " + truncateRunes(ov.Summary, 200)
			}
			docPrefix += "\n"
		}
		documents[i] = fmt.Sprintf("%s[%s | p.%d | §%s]\n%s", docPrefix, s.FileName, s.Page, s.SectionHeading, s.Text)
	}

	results, meta, err := rerank.Rerank(ctx, query, documents, rerankRequestTopK)
	if err != nil {
		// Best-effort step: keep the retrieval (RRF) order instead of failing the
		// whole query. The candidates in `sources` are already RRF-ordered.
		if ctx.Err() != nil {
			// Cancelled by the caller, typically the speculative fallback
			// search once the primary search found evidence: not a reranker
			// failure, so it is not traced as one.
			span.SetAttributes(attribute.Bool("rag.rerank.cancelled", true))
		} else {
			logging.Ctx(ctx).Warnf("[rerank] failed, falling back to retrieval order (no rerank): %v", err)
			span.SetStatus(codes.Error, err.Error())
		}
		span.SetAttributes(attribute.Bool("rag.rerank.degraded", true))

		fallback := sources
		if len(fallback) > rerankRequestTopK {
			fallback = fallback[:rerankRequestTopK]
		}
		if metrics != nil {
			metrics.RerankInputCount = len(sources)
			metrics.RerankOutputCount = len(fallback)
		}
		return fallback, true, nil
	}

	if meta != nil {
		span.SetAttributes(
			attribute.Int("gen_ai.usage.input_tokens", meta.InputTokens),
			attribute.Int("gen_ai.usage.output_tokens", meta.OutputTokens),
			attribute.Int("rag.rerank.search_units", meta.SearchUnits),
		)
	}

	// Map reranker results back to Source structs, preserving all metadata.
	reranked := make([]Source, 0, len(results))
	var fileNames []string
	for _, r := range results {
		if r.Index < 0 || r.Index >= len(sources) {
			continue
		}
		s := sources[r.Index]
		s.Score = float32(r.RelevanceScore)
		reranked = append(reranked, s)

		fileNames = append(fileNames, fmt.Sprintf("%s (p.%d, §%s, relevance=%.6f)",
			s.FileName, s.Page, s.SectionHeading, r.RelevanceScore))
	}

	if tracing.RAGDetailTracing(ctx) {
		// The ranking as one table on the rerank span (see
		// multiQuerySearchFiltered).
		var tbl strings.Builder
		for rank, s := range reranked {
			fmt.Fprintf(&tbl, "%d. [%s | p.%d | §%s] relevance=%.6f\n   %s\n",
				rank+1, s.FileName, s.Page, s.SectionHeading, s.Score, traceSnippet(s.Text))
		}
		span.SetAttributes(tracing.LLMContentAttr(ctx, "rag.rerank.ranking", tbl.String()))
	}

	if metrics != nil {
		metrics.RerankInputCount = len(sources)
		metrics.RerankScores = make([]float64, 0, len(reranked))
		for _, s := range reranked {
			metrics.RerankScores = append(metrics.RerankScores, float64(s.Score))
		}
		if len(reranked) > 0 {
			// Source has no ChunkIndex; doc+page+heading is a stable proxy for top-1 identity.
			metrics.RerankTop1Key = fmt.Sprintf("%s:%d:%s", reranked[0].DocID, reranked[0].Page, reranked[0].SectionHeading)
		}
	}

	// Trim the low-relevance tail so weak context cannot dilute the LLM prompt.
	// The floor matters more than the threshold: reranker scores are not
	// calibrated across queries, so a query whose whole candidate set scores low
	// must still get a usable context rather than collapsing to a stub that can
	// only support a one-paragraph, single-citation answer.
	preThresholdCount := len(reranked)
	if floor := minKeptAfterThreshold(topK); len(reranked) > floor {
		filtered := make([]Source, 0, len(reranked))
		for _, s := range reranked {
			if float64(s.Score) >= relevanceThreshold {
				filtered = append(filtered, s)
			}
		}
		if len(filtered) < floor {
			// reranked is ordered by descending relevance, so the prefix is
			// the best available fill-up to the floor.
			filtered = reranked[:floor]
		}
		reranked = filtered
	}

	if metrics != nil {
		metrics.RerankOutputCount = len(reranked)
		metrics.DroppedBelowThresholdCount = preThresholdCount - len(reranked)
	}

	span.SetAttributes(
		attribute.Int("rag.rerank.output_count", len(reranked)),
		attribute.String("rag.sources.roles", roleCounts(reranked)),
		tracing.SensitiveAttr(ctx, "rag.sources", strings.Join(fileNames, ", ")),
		tracing.LLMContentAttr(ctx, "gen_ai.completion", strings.Join(fileNames, "\n")),
	)

	return reranked, false, nil
}

// generateAnswer produces the structured answer for the multi-doc pipeline.
// With selfCritique enabled the draft goes through the iterative critique loop,
// which may retrieve additional chunks; the returned source list reflects any
// growth so callers report the sources the final answer actually cites.
func generateAnswer(ctx context.Context, originalQuery string, hist answerHistory, userID string, scope CollectionScope, sources []Source, overviewMap map[string]db.DocumentOverview, selfCritique bool, guidance []string) (*CitedAnswer, []Source, error) {
	tracer := tracing.Tracer()
	ctx, span := tracer.Start(ctx, "rag.answer_generation",
		traceAttrs("chat", "answer_generation"))
	defer span.End()

	neighbors := fetchNeighborChunks(ctx, userID, sources)
	messages, contextStr := buildAnswerMessages(originalQuery, sources, overviewMap, neighbors, hist, guidance...)
	messages = withAboutImage(ctx, messages, answerModel, hist, sources)

	span.SetAttributes(
		tracing.LLMContentAttr(ctx, "gen_ai.prompt", formatMessages(messages)),
		attribute.Int("rag.context_sources", len(sources)),
		attribute.Int("rag.context_length", len(contextStr)),
	)

	opts := []llm.Option{
		llm.WithResponseFormat(answerSchemaFor(sources)),
		llm.WithReasoningEffort(answerEffort(ctx)),
	}

	rawText, _, err := llm.ChatCompletionWithModel(ctx, messages, answerModel, opts...)
	if err != nil {
		span.SetStatus(codes.Error, err.Error())
		return nil, sources, err
	}

	if selfCritique {
		span.SetAttributes(attribute.Bool("rag.self_critique", true))
		rawText, sources, neighbors = runCritiqueLoop(ctx, hist.resolvedQuery(originalQuery), rawText, sources, overviewMap, neighbors, critiqueLoopDeps{
			userID:        userID,
			model:         answerModel,
			includeBiblio: true,
			retrieve:      multiDocCritiqueRetriever(userID, scope),
		})
	}

	span.SetAttributes(tracing.LLMContentAttr(ctx, "gen_ai.completion", rawText))

	var answer CitedAnswer
	if err := json.Unmarshal([]byte(rawText), &answer); err != nil {
		span.SetStatus(codes.Error, "failed to parse structured answer")
		return nil, sources, fmt.Errorf("parse structured answer: %w", err)
	}
	counts := verifyCitations(&answer, sources, neighbors, span)
	statsFrom(ctx).recordCitations(counts)
	verifyNumericClaims(&answer, sources, neighbors, span)
	ok, grounding := groundAnswerCounts(&answer)
	recordGroundingCounts(ctx, span, grounding)
	if !ok {
		// The critique loop may have grown the sources beyond what messages
		// shows the model, so only a first-pass answer is repaired.
		if !selfCritique {
			if repaired, _ := repairGrounding(ctx, span, messages, answerModel, rawText, counts, grounding, sources, neighbors); repaired != nil {
				return repaired, sources, nil
			}
		}
		span.SetStatus(codes.Error, errAnswerNotGrounded.Error())
		return nil, sources, notGroundedError(rawText)
	}
	settleFigures(&answer, sources)
	return &answer, sources, nil
}

// formatMessages formats a slice of messages as a plain string for gen_ai.prompt.
// Each message is rendered as "[role] content" on its own line.
func formatMessages(messages []llm.Message) string {
	parts := make([]string, 0, len(messages))
	for _, m := range messages {
		parts = append(parts, fmt.Sprintf("[%s] %s", m.Role, m.Content))
	}
	return strings.Join(parts, "\n")
}

// traceAttrs returns a SpanStartOption with common gen_ai attributes.
func traceAttrs(operation, step string) oteltrace.SpanStartOption {
	return oteltrace.WithAttributes(
		attribute.String("gen_ai.operation.name", operation),
		attribute.String("gen_ai.system", aiprovider.System()),
		attribute.String("pipeline.step", step),
	)
}

// mcpChunkTopK is how many reranked chunks the MCP tools hand back. Agents
// synthesize their own answer and can call query_rag repeatedly, so they want a
// wider window than the web pipeline's LLM context — and that window must not
// drift every time RerankTopK is tuned for the web answer prompt.
const mcpChunkTopK = 16

// RunPipelineChunksOnly executes the RAG pipeline through reranking but skips
// answer generation and query rewriting. Returns the top reranked source chunks
// directly. Used by the MCP server where the client LLM formulates its own
// queries and synthesizes its own answer.
func RunPipelineChunksOnly(ctx context.Context, query, userID string, scope CollectionScope) ([]Source, error) {
	tracer := tracing.Tracer()

	ctx, rootSpan := tracer.Start(ctx, "mcp-rag-pipeline")
	ctx = tracing.WithRAGDetailSampling(ctx)
	defer func() {
		rootSpan.End()
	}()
	rootSpan.SetAttributes(
		attribute.String("gen_ai.operation.name", "retrieval"),
		tracing.LLMContentAttr(ctx, "gen_ai.prompt", query),
	)

	metrics := &pipelineMetrics{}

	// 1. Retrieval (single query, no rewriting — agents already formulate precise queries)
	sources, err := multiQuerySearch(ctx, []string{query}, userID, scope, metrics)
	if err != nil {
		rootSpan.SetStatus(codes.Error, err.Error())
		return nil, fmt.Errorf("vector search: %w", err)
	}

	// 2. Rerank
	sources, _, err = rerankSources(ctx, query, sources, mcpChunkTopK, 0, metrics)
	if err != nil {
		rootSpan.SetStatus(codes.Error, err.Error())
		return nil, fmt.Errorf("rerank: %w", err)
	}

	persistRAGMetrics(metrics, userID, "", "mcp")

	rootSpan.SetAttributes(
		attribute.Int("rag.results_count", len(sources)),
	)
	rootSpan.SetStatus(codes.Ok, "")

	return sources, nil
}

// RunPipelineSingleDocChunksOnly retrieves and reranks the most relevant
// chunks from a single document without generating an answer. Used by the MCP
// server's query_rag tool in doc_id mode — agents synthesize the answer
// themselves from the returned chunks.
func RunPipelineSingleDocChunksOnly(ctx context.Context, query, userID, docID string) ([]Source, error) {
	tracer := tracing.Tracer()

	ctx, rootSpan := tracer.Start(ctx, "mcp-single-doc-pipeline")
	ctx = tracing.WithRAGDetailSampling(ctx)
	defer func() {
		rootSpan.End()
	}()
	rootSpan.SetAttributes(
		attribute.String("gen_ai.operation.name", "retrieval"),
		tracing.LLMContentAttr(ctx, "gen_ai.prompt", query),
		attribute.String("rag.doc_id", docID),
	)

	metrics := &pipelineMetrics{}

	// 1. Retrieval (single query, no rewriting — agents already formulate precise queries)
	sources, err := singleDocSearch(ctx, []string{query}, docID, userID)
	if err != nil {
		rootSpan.SetStatus(codes.Error, err.Error())
		return nil, fmt.Errorf("single-doc search: %w", err)
	}

	// 2. Rerank
	sources, _, err = rerankSources(ctx, query, sources, singleDocTopK, 0, metrics)
	if err != nil {
		rootSpan.SetStatus(codes.Error, err.Error())
		return nil, fmt.Errorf("rerank: %w", err)
	}

	persistRAGMetrics(metrics, userID, "", "mcp_single_doc")

	rootSpan.SetAttributes(
		attribute.Int("rag.results_count", len(sources)),
	)
	rootSpan.SetStatus(codes.Ok, "")

	return sources, nil
}

// cleanJSON strips markdown code fences from LLM JSON responses.
func cleanJSON(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "```json")
	s = strings.TrimPrefix(s, "```")
	s = strings.TrimSuffix(s, "```")
	return strings.TrimSpace(s)
}

// singleDocRerankCandidates is the number of hybrid-search candidates pulled
// from a single document before reranking trims to SingleDocTopK.
const singleDocRerankCandidates = 40

// singleDocSearch retrieves the most relevant chunks from a specific document
// using multiple query variants and 4-vector hybrid search, dedupes by chunk
// index (keeping the best per-variant fused score), and returns up to
// singleDocRerankCandidates candidates for the reranker to trim.
func singleDocSearch(ctx context.Context, queries []string, docID, userID string) ([]Source, error) {
	tracer := tracing.Tracer()
	ctx, span := tracer.Start(ctx, "rag.single_doc_search")
	defer span.End()

	span.SetAttributes(
		attribute.String("gen_ai.operation.name", "retrieval"),
		tracing.LLMContentAttr(ctx, "gen_ai.prompt", strings.Join(queries, "\n")),
		attribute.String("rag.doc_id", docID),
		attribute.Int("rag.top_k", singleDocTopK),
		attribute.Int("rag.rerank_candidates", singleDocRerankCandidates),
	)

	embeddings, err := rag.EmbedTextsCtx(ctx, queries)
	if err != nil {
		span.SetStatus(codes.Error, err.Error())
		return nil, fmt.Errorf("embed queries: %w", err)
	}

	// The variants are independent Qdrant round trips: run them together, as
	// the multi-document search does, instead of one after another.
	perVariant := make([][]*rag.SearchResult, len(embeddings))
	var wg sync.WaitGroup
	for i, emb := range embeddings {
		wg.Add(1)
		go func() {
			defer logging.Recover(ctx, "conversation.singleDocSearch")
			defer wg.Done()
			results, searchErr := rag.SearchChunksByDocID(ctx, emb, queries[i], docID, userID, singleDocRerankCandidates)
			if searchErr != nil {
				logging.Ctx(ctx).Warnf("[single_doc_search] variant[%d] failed (continuing): %v", i+1, searchErr)
				return
			}
			perVariant[i] = results
		}()
	}
	wg.Wait()

	// Merged in variant order, so the outcome does not depend on which search
	// answered first.
	chunkIndexMap := make(map[int]*rag.SearchResult)
	for _, results := range perVariant {
		for _, r := range results {
			if existing, ok := chunkIndexMap[r.ChunkIndex]; !ok || r.Score > existing.Score {
				chunkIndexMap[r.ChunkIndex] = r
			}
		}
	}

	sources := make([]Source, 0, len(chunkIndexMap))
	for _, r := range chunkIndexMap {
		src := sourceFromResult(r)
		src.Score = r.Score
		sources = append(sources, src)
	}
	sort.Slice(sources, func(i, j int) bool { return sources[i].Score > sources[j].Score })
	if len(sources) > singleDocRerankCandidates {
		sources = sources[:singleDocRerankCandidates]
	}

	span.SetAttributes(attribute.Int("rag.results_count", len(sources)))
	return sources, nil
}

// RunPipelineSingleDoc executes the chat-with-paper pipeline for a single document.
// Unlike the full multi-doc pipeline it:
//   - uses single-document multi-query retrieval (singleDocSearch)
//   - uses a paper-focused answer generation prompt
//
// When selfCritique is true the draft is reviewed against the excerpts and
// revised if needed.
func RunPipelineSingleDoc(ctx context.Context, id, query, userID, docID string, hist answerHistory, selfCritique bool) (*createResponse, error) {
	tracer := tracing.Tracer()
	ctx, rootSpan := tracer.Start(ctx, "rag.single_doc_pipeline")
	ctx = tracing.WithRAGDetailSampling(ctx)
	defer func() {
		rootSpan.End()
	}()
	rootSpan.SetAttributes(conversationAttrs(ctx, id)...)
	rootSpan.SetAttributes(
		attribute.String("gen_ai.operation.name", "chat"),
		tracing.LLMContentAttr(ctx, "gen_ai.prompt", query),
		attribute.String("rag.doc_id", docID),
	)

	traceUUID := langsmithRunID(ctx, rootSpan)

	decisionCh := routeRequestAsync(ctx, query, routeScope{SingleDoc: true, FollowUp: hist.isFollowUp(), About: hist.About != nil})

	// Fetch document metadata early to provide context for query rewriting.
	docCtx := ""
	if doc, docErr := db.GetDocument(docID); docErr == nil {
		var parts []string
		if doc.FileName != "" {
			parts = append(parts, "Title: "+doc.FileName)
		}
		if doc.Authors != "" {
			parts = append(parts, "Authors: "+doc.Authors)
		}
		if doc.Abstract != "" {
			parts = append(parts, "Abstract: "+doc.Abstract)
		}
		if len(parts) > 0 {
			docCtx = strings.Join(parts, "\n")
		}
	}

	// 1. Plan the query: resolve a follow-up and write the search variants.
	plan := planQueries(ctx, id, query, hist, docCtx)
	hist.Standalone, hist.FollowUp = plan.standalone, plan.followUp
	settleAbout(ctx, &hist, userID, CollectionScope{DocIDs: []string{docID}})
	ctx = withAnswerEffort(ctx, effortFor(plan.intent))
	searchQuery, rewrittenQueries := plan.searchQuery, singleDocQueries(plan)
	primaryRewritten := rewrittenQueries[0]

	// 2. Multi-query retrieval scoped to the single document, then rerank
	// and trim to SingleDocTopK (no diversity filter within one paper) —
	// unless the question only reworks the previous answer, whose passages
	// are reused.
	sources := reusedSingleDocSources(ctx, plan, hist, userID, docID)
	var first firstSearch
	if len(sources) == 0 {
		var err error
		sources, err = singleDocSearch(ctx, rewrittenQueries, docID, userID)
		if err != nil {
			logging.Ctx(ctx).Errorf("[conversation %s] single doc search error: %v", id, err)
			rootSpan.SetStatus(codes.Error, err.Error())
			return nil, fmt.Errorf("single doc search: %w", err)
		}
		metrics := &pipelineMetrics{}
		var degraded bool
		sources, degraded, err = rerankSources(ctx, searchQuery, sources, singleDocTopK, 0, metrics)
		if err != nil {
			logging.Ctx(ctx).Errorf("[conversation %s] rerank error: %v", id, err)
			rootSpan.SetStatus(codes.Error, err.Error())
			return nil, fmt.Errorf("rerank: %w", err)
		}
		sources = demoteNoiseSections(sources, searchQuery)
		persistRAGMetrics(metrics, userID, id, "single_doc")
		first = firstSearchOf(sources, degraded)
	}

	if reply := policyReply(ctx, rootSpan, id, query, traceUUID, <-decisionCh, first, sources); reply != nil {
		return reply, nil
	}
	sources = withAboutSources(hist, sources)
	if !hasSufficientSingleDocEvidence(sources) {
		rootSpan.SetAttributes(attribute.Bool("rag.evidence_sufficient", false))
		return guardedResponse(id, query, traceUUID, RequestAllow), nil
	}
	rootSpan.SetAttributes(attribute.Bool("rag.evidence_sufficient", true))

	// 3. Prefer the author-written abstract over the generated summary when
	// available — abstracts are denser, more accurate, and citeable.
	docSummary := ""
	if doc, derr := db.GetDocument(docID); derr == nil && doc != nil && doc.Abstract != "" {
		docSummary = doc.Abstract
	} else {
		if s, sumErr := db.GetDocumentSummary(docID); sumErr == nil {
			docSummary = s
		} else {
			logging.Ctx(ctx).Warnf("[conversation %s] failed to fetch doc summary (continuing): %v", id, sumErr)
		}
	}

	sources = attachFigures(ctx, figureQuestion(query, hist), sources, false)

	// 4. Answer generation with single-doc optimised prompt.
	neighbors := fetchNeighborChunks(ctx, userID, sources)
	messages, contextStr := buildSingleDocAnswerMessages(query, sources, docSummary, neighbors, hist)
	messages = withAboutImage(ctx, messages, singleDocAnswerModel, hist, sources)
	span4Ctx, span4 := tracer.Start(ctx, "rag.answer_generation", traceAttrs("chat", "answer_generation"))
	span4.SetAttributes(
		tracing.LLMContentAttr(ctx, "gen_ai.prompt", formatMessages(messages)),
		attribute.Int("rag.context_sources", len(sources)),
		attribute.Int("rag.context_length", len(contextStr)),
	)

	opts := []llm.Option{
		llm.WithResponseFormat(answerSchemaFor(sources)),
		llm.WithReasoningEffort(answerEffort(ctx)),
	}
	rawText, _, genErr := llm.ChatCompletionWithModel(span4Ctx, messages, singleDocAnswerModel, opts...)
	if genErr != nil {
		span4.SetStatus(codes.Error, genErr.Error())
		span4.End()
		logging.Ctx(ctx).Errorf("[conversation %s] answer generation error: %v", id, genErr)
		rootSpan.SetStatus(codes.Error, genErr.Error())
		return nil, fmt.Errorf("answer generation: %w", genErr)
	}

	if selfCritique {
		span4.SetAttributes(attribute.Bool("rag.self_critique", true))
		rawText, sources, neighbors = runCritiqueLoop(span4Ctx, hist.resolvedQuery(query), rawText, sources, nil, neighbors, critiqueLoopDeps{
			userID:        userID,
			model:         singleDocAnswerModel,
			includeBiblio: false,
			retrieve:      singleDocCritiqueRetriever(docID, userID),
		})
	}

	span4.SetAttributes(tracing.LLMContentAttr(ctx, "gen_ai.completion", rawText))
	span4.End()

	var citedAnswer CitedAnswer
	if err := json.Unmarshal([]byte(rawText), &citedAnswer); err != nil {
		rootSpan.SetStatus(codes.Error, err.Error())
		return nil, fmt.Errorf("parse cited answer: %w", err)
	}
	counts := verifyCitations(&citedAnswer, sources, neighbors, span4)
	statsFrom(ctx).recordCitations(counts)
	verifyNumericClaims(&citedAnswer, sources, neighbors, span4)
	if ok, grounding := groundAnswerCounts(&citedAnswer); !ok {
		recordGroundingCounts(ctx, rootSpan, grounding)
		var repaired *CitedAnswer
		if !selfCritique {
			repaired, _ = repairGrounding(ctx, rootSpan, messages, singleDocAnswerModel, rawText, counts, grounding, sources, neighbors)
		}
		if repaired == nil {
			return unansweredReply(ctx, rootSpan, id, query, traceUUID, hist.resolvedQuery(query), basisExcerpts, firstSearch{}, notGroundedError(rawText)), nil
		}
		citedAnswer = *repaired
	} else {
		recordGroundingCounts(ctx, rootSpan, grounding)
		settleFigures(&citedAnswer, sources)
	}
	// The final pass: provenance, the claim–quote support check and the
	// summary check (integrity.go).
	next := startNextQuestions(ctx, query, hist, &citedAnswer, sources)
	final := finalizeAnswer(ctx, hist.resolvedQuery(query), &citedAnswer, sources, nil, nil)
	final = settleNotStated(final, basisExcerpts, query, hist.resolvedQuery(query))
	final = next.addTo(ctx, final)

	answerJSON, err := json.Marshal(final)
	if err != nil {
		rootSpan.SetStatus(codes.Error, err.Error())
		return nil, fmt.Errorf("marshal cited answer: %w", err)
	}

	rootSpan.SetAttributes(
		tracing.LLMContentAttr(ctx, "gen_ai.completion", string(answerJSON)),
		tracing.SensitiveAttr(ctx, "rag.rewritten_queries", strings.Join(rewrittenQueries, "\n")),
	)
	rootSpan.SetStatus(codes.Ok, "")

	return &createResponse{
		ID:               id,
		Query:            query,
		Status:           "grounded",
		RewrittenQuery:   primaryRewritten,
		StructuredAnswer: string(answerJSON),
		Sources:          sources,
		TraceID:          traceUUID,
	}, nil
}

// persistRAGMetrics writes one telemetry row for the completed run.
// Failures are logged and swallowed so they cannot break the user-facing pipeline.
func persistRAGMetrics(m *pipelineMetrics, userID, conversationID, pipeline string) {
	if m == nil {
		return
	}
	row := db.RAGQueryMetric{
		UserID:                     userID,
		ConversationID:             conversationID,
		Pipeline:                   pipeline,
		NumCandidates:              m.NumCandidates,
		RerankInputCount:           m.RerankInputCount,
		RerankOutputCount:          m.RerankOutputCount,
		DroppedBelowThresholdCount: m.DroppedBelowThresholdCount,
		TextDenseScores:            m.TextDenseScores,
		HeadingDenseScores:         m.HeadingDenseScores,
		TextSparseScores:           m.TextSparseScores,
		HeadingSparseScores:        m.HeadingSparseScores,
		CrossQueryRRFScores:        m.CrossQueryRRFScores,
		RerankScores:               m.RerankScores,
	}
	if m.RRFTop1Key != "" && m.RerankTop1Key != "" {
		row.RerankTop1EqRRFTop1 = sql.NullBool{Bool: m.RRFTop1Key == m.RerankTop1Key, Valid: true}
	}
	if !ext.RecordAnalytics {
		// Only the operator dashboards read these rows.
		return
	}
	if err := db.InsertRAGQueryMetric(row); err != nil {
		logging.Errorf("[rag_metrics] insert failed: %v", err)
	}
}

// traceDetailRows is how many retrieval results a variant's detail table
// lists; the rest are counted.
const traceDetailRows = 30

// traceSnippet is the start of a passage, on one line, for a detail table.
func traceSnippet(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	if r := []rune(text); len(r) > 240 {
		return string(r[:240]) + "…"
	}
	return text
}
