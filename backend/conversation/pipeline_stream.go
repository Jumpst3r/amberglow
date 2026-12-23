package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	oteltrace "go.opentelemetry.io/otel/trace"

	"github.com/Jumpst3r/amberglow/backend/aiusage"
	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/rag"
	"github.com/Jumpst3r/amberglow/backend/tracing"
)

// SSEEvent represents a server-sent event emitted by the streaming pipeline.
type SSEEvent struct {
	Event string // "stage", "sources", "tldr", "markdown_delta", "part_end", "tldr_pending", "part_pending", "pending_reset", "warning", "done", "error"
	Data  string // JSON-encoded payload
}

// rerankDegradedMessage is shown as a non-fatal banner when reranking is
// unavailable and results fall back to retrieval order.
const rerankDegradedMessage = "Reranking was temporarily unavailable, so results are shown in their original retrieval order and may be less precisely ranked."

// RunPipelineStream executes the full RAG pipeline, emitting SSE events via
// the emit callback as each stage completes and as answer chunks arrive.
// When selfCritique is true, a non-streamed draft is reviewed against the
// sources (SSE stage "critique") and the final answer is replayed as events.
// When one search is not enough the question is researched before it is
// answered (research_pipeline.go), as far as rs allows.
func RunPipelineStream(ctx context.Context, id, query, userID string, scope CollectionScope, hist answerHistory, selfCritique bool, rs researchSettings, emit func(SSEEvent)) (*createResponse, error) {
	tracer := tracing.Tracer()

	started := time.Now()
	ctx, rootSpan := tracer.Start(ctx, "rag.pipeline")
	ctx = tracing.WithRAGDetailSampling(ctx)
	ctx = withEmbedCache(withOverviewCache(ctx))
	defer func() {
		rootSpan.End()
	}()
	emit = traceFirstText(rootSpan, emit)
	rootSpan.SetAttributes(conversationAttrs(ctx, id)...)
	rootSpan.SetAttributes(
		attribute.String("gen_ai.operation.name", "chat"),
		tracing.LLMContentAttr(ctx, "gen_ai.prompt", query),
		attribute.Bool("rag.self_critique", selfCritique),
	)
	// A question that opens by asking for research ("research …") is
	// researched as if the reader had pressed Research deeper.
	if rs.enabled && !rs.requested && typedResearchRequest(query) {
		rs.requested = true
		rootSpan.SetAttributes(attribute.Bool("rag.research.typed_request", true))
	}

	traceUUID := langsmithRunID(ctx, rootSpan)

	decision := &guardDecision{ch: routeRequestAsync(ctx, query, routeScope{Collection: !scope.Empty(), Papers: len(scope.DocIDs) > 0, FollowUp: hist.isFollowUp(), About: hist.About != nil})}

	// 0-1. Plan the query: resolve a follow-up, read how it relates to the
	// conversation, classify the intent and write the search variants, in
	// one light-model call.
	emitStage(emit, "rewrite", "running")
	plan := planQueries(ctx, id, query, hist, scope.PromptContext())
	emitStage(emit, "rewrite", "done")
	hist.Standalone, hist.FollowUp = plan.standalone, plan.followUp
	settleAbout(ctx, &hist, userID, scope)
	ctx = withAnswerEffort(ctx, effortFor(plan.intent))
	rewrittenQueries := plan.queries
	emitPlan(emit, plan)

	// 3-4. Retrieval, reranking and diversification, shaped by the plan. A
	// question that reaches beyond the library also starts its OpenAlex
	// search now, alongside.
	run := newResearchRun(hist.resolvedQuery(query), userID, scope, emit)
	emitStage(emit, "search", "running")
	run.startFirstSearch()
	// Only for a question the guard has already let through: nothing goes
	// to OpenAlex for one it may refuse.
	if d, ok := decision.ready(); ok && d == RequestAllow && seedEarly(plan, rs) {
		run.startSeed(ctx, plan)
	}
	ret, err := retrieveMultiDoc(ctx, plan, hist, userID, scope, func() {
		emitStage(emit, "search", "done")
		emitStage(emit, "rerank", "running")
	})
	run.finishFirstSearch(ret, err != nil)
	if err != nil {
		run.skipSeed()
		logging.Ctx(ctx).Errorf("[conversation %s] retrieval error: %v", id, err)
		rootSpan.SetStatus(codes.Error, err.Error())
		return nil, err
	}
	if ret.degraded {
		emitWarning(emit, rerankDegradedMessage)
	}
	sources := ret.sources
	emitStage(emit, "rerank", "done")

	if !ret.reused {
		persistRAGMetrics(ret.metrics, userID, id, "multi_doc")
	}
	stats := statsFrom(ctx)
	stats.recordRetrieval("multi_doc", rewrittenQueries, ret.metrics, ret.degraded)
	stats.recordPlan(plan, ret.strategy)
	stats.recordContext(len(sources))

	// 4a. Research, when the plan or the first search's evidence says one
	// search is not enough.
	degraded := ret.degraded
	evidence := evidenceStrong
	var first firstSearch
	if !ret.reused {
		evidence = hist.evidence(assessEvidence(sources, ret.degraded))
		first = firstSearchOf(sources, ret.degraded)
	}
	if a, ok := first.scoreAttr(); ok {
		rootSpan.SetAttributes(a)
	}
	stats.recordFirstSearch(first)
	trigger, external := researchDecision(plan, ret, evidence, scope, rs)
	// Research costs many model calls and sends queries outside: a request
	// the guard refuses (often one the library has nothing for, which is
	// what triggers research) is refused before any of it.
	if trigger != "" && effectiveDecision(rootSpan, decision.wait(), first) != RequestAllow {
		trigger = ""
	}
	// Research spends several model calls before the answer's own. An
	// allowance with too little left for both answers from the first search,
	// as it would without research, rather than running out halfway.
	if trigger != "" && !aiusage.Affords(ctx, researchReserveMicros()) {
		trigger = ""
		emitWarning(emit, researchCreditsMessage)
	}
	if trigger != "" {
		// Research answers draw on more, and more varied, sources.
		ctx = withAnswerEffort(ctx, synthesisReasoningEffort)
		// A degraded final ranking still leaves every passage its own
		// search's score (selectResearchSources), so the answer is judged on
		// those: the reader is warned, the evidence gate is not bypassed.
		var rankDegraded bool
		sources, rankDegraded = researchFurther(ctx, id, scope, hist, plan, ret, trigger, external, rs, run, emit)
		if rankDegraded {
			emitWarning(emit, rerankDegradedMessage)
		}
		stats.recordContext(len(sources))
	} else {
		run.skipSeed()
	}
	// A withheld answer offers research only when it has not just run.
	first.offerResearch = rs.enabled && trigger == ""

	return answerMultiDocStream(ctx, multiDocAnswer{
		id: id, query: query, traceID: traceUUID, userID: userID, scope: scope, hist: hist,
		selfCritique: selfCritique, intent: plan.intent, rewritten: rewrittenQueries,
		reused: ret.reused, degraded: degraded, decisionCh: decision.channel(),
		first: first, started: started,
		// Research ran because, or although, the library's own search
		// found little: an answer that then rests on outside papers says so
		// (withOutsideNotice).
		libraryWeak: trigger != "" && libraryWeak(ret, first),
	}, sources, emit)
}

// guardDecision is the guard's decision on a request, read once by whoever
// needs it first.
type guardDecision struct {
	ch  <-chan RequestDecision
	got bool
	d   RequestDecision
}

// ready returns the decision if it has arrived, without waiting.
func (g *guardDecision) ready() (RequestDecision, bool) {
	if g.got {
		return g.d, true
	}
	select {
	case d := <-g.ch:
		g.got, g.d = true, d
		return d, true
	default:
		return g.d, false
	}
}

// wait returns the decision, waiting for it if need be.
func (g *guardDecision) wait() RequestDecision {
	if !g.got {
		g.d, g.got = <-g.ch, true
	}
	return g.d
}

// channel is the decision as a channel again, for answerMultiDocStream.
func (g *guardDecision) channel() <-chan RequestDecision {
	if !g.got {
		return g.ch
	}
	c := make(chan RequestDecision, 1)
	c <- g.d
	return c
}

// multiDocAnswer is what answerMultiDocStream needs from the retrieval that
// came before it.
type multiDocAnswer struct {
	id, query, traceID, userID string
	scope                      CollectionScope
	hist                       answerHistory
	selfCritique               bool
	intent                     questionIntent
	rewritten                  []string
	// reused passages were judged on an earlier turn: no evidence gate.
	reused, degraded bool
	decisionCh       <-chan RequestDecision
	// first is what the first library search found, before any research.
	first firstSearch
	// libraryWeak is set when research ran and the library's own first
	// search found nothing that clears the evidence gate.
	libraryWeak bool
	// started is when the pipeline started, for the trace.
	started time.Time
}

// answerMultiDocStream is the multi-paper pipelines' common end: the policy
// decision and the evidence gate, then the overviews and neighbours the
// prompt needs, then the streamed, verified answer.
func answerMultiDocStream(ctx context.Context, a multiDocAnswer, sources []Source, emit func(SSEEvent)) (*createResponse, error) {
	rootSpan := oteltrace.SpanFromContext(ctx)
	id, query, traceUUID, userID := a.id, a.query, a.traceID, a.userID
	stats := statsFrom(ctx)

	if reply := policyReply(ctx, rootSpan, id, query, traceUUID, <-a.decisionCh, a.first, sources); reply != nil {
		return reply, nil
	}
	evidence := evidenceStrong
	if !a.reused {
		evidence = a.hist.evidence(assessEvidence(sources, a.degraded))
	}
	stats.recordEvidence(evidence)
	rootSpan.SetAttributes(
		attribute.Bool("rag.evidence_sufficient", evidence != evidenceNone),
		attribute.String("rag.evidence", evidence.String()),
	)
	rootSpan.SetAttributes(evidenceScoreAttrs(sources, a.degraded)...)
	if evidence == evidenceNone {
		return withSuggestions(ctx, insufficientEvidenceResponse(id, query, traceUUID, sources), query, sources), nil
	}
	if evidence == evidenceWeak {
		emitWarning(emit, weakEvidenceMessage)
	}
	sources = withAboutSources(a.hist, sources)
	// A follow-up about the previous answer keeps the passages it cited,
	// whatever the new search chose (history.go, Carried passages).
	if carried := withCarriedSources(ctx, &a.hist, userID, a.scope, sources); len(carried) != len(sources) {
		sources = carried
		stats.recordContext(len(sources))
	}
	sources = attachFigures(ctx, figureQuestion(query, a.hist), sources, false)
	guidance := answerGuidance(a.intent, evidence == evidenceWeak)
	if hasExternal(sources) {
		guidance = append(guidance, externalSourcesAppendix)
		if a.libraryWeak {
			guidance = append(guidance, outsideMainlyAppendix)
		}
	}

	// Emit sources so the frontend can display them while answer generates.
	// Sent before the overview lookup below, which only the answer prompt
	// needs, so the reader sees the passages a database round trip sooner.
	emitSources(emit, sources)

	// 4b. Document overviews (biblio + abstract) and the neighbouring chunks
	// of each source are independent lookups: run them together. The
	// overviews were mostly loaded by the reranker already (overviewCache).
	docIDs := make([]string, 0, len(sources))
	seenDocs := make(map[string]bool)
	for _, s := range sources {
		if !seenDocs[s.DocID] {
			docIDs = append(docIDs, s.DocID)
			seenDocs[s.DocID] = true
		}
	}
	var overviewMap map[string]db.DocumentOverview
	var neighbors map[string]*rag.NeighborChunk
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer logging.Recover(ctx, "conversation.answerMultiDocStream")
		defer wg.Done()
		neighbors = fetchNeighborChunks(ctx, userID, sources)
	}()
	overviewMap, err := documentOverviews(ctx, docIDs)
	if err != nil {
		logging.Ctx(ctx).Warnf("[conversation %s] failed to fetch doc overviews (continuing without): %v", id, err)
		overviewMap = nil
	}
	// Paper relation labels for a list or survey question (relations.go),
	// started as soon as the context and its overviews are known, while the
	// neighbours load. The answer waits for them only so long; labels that
	// come later still reach the final pass.
	relations := startPaperRelations(ctx, a.started, a.hist.resolvedQuery(query), a.intent, sources, overviewMap, a.degraded)
	defer relations.stop()
	wg.Wait()
	guidance = append(guidance, relations.forAnswer().guidance(a.intent)...)

	// 5. Streaming answer generation. Self-critique may retrieve additional
	// chunks mid-loop, so the final source list comes back from generation.
	emitStage(emit, "generating", "running")
	answer, answerJSON, sources, err := generateAnswerStream(ctx, query, a.hist, userID, a.scope, sources, overviewMap, neighbors, a.selfCritique, emit, guidance)
	if err != nil {
		if errors.Is(err, errAnswerNotGrounded) {
			return unansweredReply(ctx, rootSpan, id, query, traceUUID, a.hist.resolvedQuery(query), basisLibrary, a.first, err), nil
		}
		logging.Ctx(ctx).Errorf("[conversation %s] answer generation error: %v", id, err)
		rootSpan.SetStatus(codes.Error, err.Error())
		return nil, fmt.Errorf("answer generation: %w", err)
	}
	// The final pass (integrity.go): provenance, the claim–quote support
	// check and the summary check on the saved answer, which replaces the
	// streamed one when it is done.
	next := startNextQuestions(ctx, query, a.hist, answer, sources)
	reviewed := finalizeAnswer(ctx, a.hist.resolvedQuery(query), answer, sources, overviewMap, relations.forIntegrity())
	reviewed = settleNotStated(reviewed, basisLibrary, query, a.hist.resolvedQuery(query))
	if reviewed != answer {
		answerJSON = mustJSON(reviewed)
	}
	if hasExternal(sources) {
		rootSpan.SetAttributes(externalCitationAttrs(reviewed, sources)...)
		// The reader is told, in fixed words rather than the model's, when
		// the library does not cover the question and the answer comes
		// mostly from outside it.
		outside := a.libraryWeak && mostlyOutside(reviewed, sources)
		rootSpan.SetAttributes(attribute.Bool("rag.research.outside_only", outside))
		if outside {
			reviewed = withOutsideNotice(reviewed, citesOnlyOutside(reviewed, sources))
			answerJSON = mustJSON(reviewed)
		}
	}
	if asked := next.addTo(ctx, reviewed); asked != reviewed {
		answerJSON = mustJSON(asked)
	}
	emitStage(emit, "generating", "done")

	rootSpan.SetAttributes(
		tracing.LLMContentAttr(ctx, "gen_ai.completion", answerJSON),
		tracing.SensitiveAttr(ctx, "rag.rewritten_queries", strings.Join(a.rewritten, "\n")),
	)
	rootSpan.SetStatus(codes.Ok, "")

	return &createResponse{
		ID:               id,
		Query:            query,
		Status:           "grounded",
		RewrittenQuery:   firstOrEmpty(a.rewritten),
		StructuredAnswer: answerJSON,
		Sources:          sources,
		TraceID:          traceUUID,
	}, nil
}

func firstOrEmpty(xs []string) string {
	if len(xs) == 0 {
		return ""
	}
	return xs[0]
}

// generateAnswerStream produces the streamed answer for the multi-doc
// pipeline. With selfCritique enabled the draft goes through the iterative
// critique loop instead of live streaming (the final pass is not known until
// the loop exits), and the returned source list reflects any chunks the loop
// retrieved.
func generateAnswerStream(ctx context.Context, originalQuery string, hist answerHistory, userID string, scope CollectionScope, sources []Source, overviewMap map[string]db.DocumentOverview, neighbors map[string]*rag.NeighborChunk, selfCritique bool, emit func(SSEEvent), guidance []string) (*CitedAnswer, string, []Source, error) {
	tracer := tracing.Tracer()
	ctx, span := tracer.Start(ctx, "rag.answer_generation",
		traceAttrs("chat", "answer_generation"))
	defer span.End()

	messages, contextStr := buildAnswerMessages(originalQuery, sources, overviewMap, neighbors, hist, guidance...)
	messages = withAboutImage(ctx, messages, answerModel, hist, sources)

	span.SetAttributes(
		tracing.LLMContentAttr(ctx, "gen_ai.prompt", formatMessages(messages)),
		attribute.Int("rag.context_sources", len(sources)),
		attribute.Int("rag.context_length", len(contextStr)),
	)

	// Self-critique: generate the draft without streaming it, refine it through
	// the iterative critique loop (which may retrieve additional chunks), then
	// replay the final answer through the standard SSE events. The parsed draft
	// is the fallback if the loop output is unusable.
	if selfCritique {
		span.SetAttributes(attribute.Bool("rag.self_critique", true))
		draftJSON, err := generateDraftAnswer(ctx, messages, answerModel, sources)
		if err != nil {
			span.SetStatus(codes.Error, err.Error())
			return nil, "", sources, fmt.Errorf("draft answer: %w", err)
		}
		var draft CitedAnswer
		if err := json.Unmarshal([]byte(draftJSON), &draft); err != nil {
			span.SetStatus(codes.Error, "failed to parse draft answer")
			return nil, "", sources, fmt.Errorf("parse draft answer: %w", err)
		}
		emitDraftPreview(emit, &draft)
		emitStage(emit, "critique", "running")
		var finalJSON string
		finalJSON, sources, neighbors = runCritiqueLoop(ctx, hist.resolvedQuery(originalQuery), draftJSON, sources, overviewMap, neighbors, critiqueLoopDeps{
			userID:         userID,
			model:          answerModel,
			includeBiblio:  true,
			retrieve:       multiDocCritiqueRetriever(userID, scope),
			onIteration:    func(iter int) { emitCritiqueProgress(emit, iter) },
			onSourcesGrown: func(all []Source) { emitSources(emit, all) },
		})

		answer, rawJSON := &draft, draftJSON
		var final CitedAnswer
		if err := json.Unmarshal([]byte(finalJSON), &final); err != nil {
			logging.Ctx(ctx).Warnf("[self_critique] final answer unparsable, falling back to draft: %v", err)
			span.SetAttributes(attribute.Bool("rag.self_critique.degraded", true))
		} else {
			answer, rawJSON = &final, finalJSON
		}
		answer = groundCritiquedAnswer(ctx, span, answer, rawJSON, sources, neighbors, func(raw string, c citationCounts, g groundingCounts) *CitedAnswer {
			// The loop may have added sources the first prompt did not show:
			// the repair is shown the ones the answer's indices refer to.
			msgs, _ := buildAnswerMessages(originalQuery, sources, overviewMap, neighbors, hist, guidance...)
			msgs = withAboutImage(ctx, msgs, answerModel, hist, sources)
			repaired, _ := repairGrounding(ctx, span, msgs, answerModel, raw, c, g, sources, neighbors)
			return repaired
		})
		if answer == nil {
			span.SetStatus(codes.Error, errAnswerNotGrounded.Error())
			return nil, "", sources, notGroundedError(rawJSON)
		}
		emitParsedAnswer(answer, emit)
		emitStage(emit, "critique", "done")
		answerJSON, err := json.Marshal(answer)
		if err != nil {
			span.SetStatus(codes.Error, "failed to marshal cited answer")
			return nil, "", sources, fmt.Errorf("marshal cited answer: %w", err)
		}
		span.SetAttributes(tracing.LLMContentAttr(ctx, "gen_ai.completion", string(answerJSON)))
		return answer, string(answerJSON), sources, nil
	}

	// Each part is shown as soon as its quotes verify (see partVerifier).
	answer, _, err := streamVerifiedAnswer(ctx, messages, answerModel, sources, neighbors, emit, span)
	if err != nil {
		return nil, "", sources, err
	}
	span.SetAttributes(tracing.LLMContentAttr(ctx, "gen_ai.completion", mustJSON(answer)))

	answerJSON, err := json.Marshal(answer)
	if err != nil {
		span.SetStatus(codes.Error, "failed to marshal cited answer")
		return nil, "", sources, fmt.Errorf("marshal cited answer: %w", err)
	}

	return answer, string(answerJSON), sources, nil
}

// emitDraftPreview sends the self-critique draft's summary while the draft is
// checked, so the reader has something real to read during the review
// instead of placeholder lines. Only the summary goes out: it carries no
// citations, and the body may still change. The client labels it a draft and
// replaces it with the final answer's own events.
func emitDraftPreview(emit func(SSEEvent), draft *CitedAnswer) {
	tldr := strings.TrimSpace(draft.TLDR)
	if tldr == "" {
		return
	}
	data, _ := json.Marshal(map[string]string{"tldr": tldr})
	emit(SSEEvent{Event: "draft", Data: string(data)})
}

func emitStage(emit func(SSEEvent), stage, status string) {
	data, _ := json.Marshal(map[string]string{"stage": stage, "status": status})
	emit(SSEEvent{Event: "stage", Data: string(data)})
}

// emitCritiqueProgress marks the critique stage as running and carries the
// 1-based refinement iteration so the frontend can surface loop progress.
func emitCritiqueProgress(emit func(SSEEvent), iteration int) {
	data, _ := json.Marshal(map[string]interface{}{"stage": "critique", "status": "running", "iteration": iteration})
	emit(SSEEvent{Event: "stage", Data: string(data)})
}

// emitSources (re-)sends the full source list. The frontend replaces its list
// wholesale; sources are only ever appended, so citation indices stay stable.
func emitSources(emit func(SSEEvent), sources []Source) {
	data, _ := json.Marshal(sources)
	emit(SSEEvent{Event: "sources", Data: string(data)})
}

// emitWarning emits a non-fatal warning to the client. Unlike "error", the
// pipeline keeps running; the frontend surfaces it as a dismissible banner.
func emitWarning(emit func(SSEEvent), message string) {
	data, _ := json.Marshal(map[string]string{"message": message})
	emit(SSEEvent{Event: "warning", Data: string(data)})
}

// RunPipelineSingleDocStream executes the streaming chat-with-paper pipeline.
// It mirrors RunPipelineSingleDoc but emits SSE events as each stage completes.
// When selfCritique is true the draft is generated without streaming and
// reviewed before the final answer is replayed.
func RunPipelineSingleDocStream(ctx context.Context, id, query, userID, docID string, hist answerHistory, selfCritique bool, emit func(SSEEvent)) (*createResponse, error) {
	tracer := tracing.Tracer()

	ctx, rootSpan := tracer.Start(ctx, "rag.single_doc_pipeline")
	ctx = tracing.WithRAGDetailSampling(ctx)
	defer func() {
		rootSpan.End()
	}()
	emit = traceFirstText(rootSpan, emit)
	rootSpan.SetAttributes(conversationAttrs(ctx, id)...)
	rootSpan.SetAttributes(
		attribute.String("gen_ai.operation.name", "chat"),
		tracing.LLMContentAttr(ctx, "gen_ai.prompt", query),
		attribute.String("rag.doc_id", docID),
		attribute.Bool("rag.self_critique", selfCritique),
	)

	traceUUID := langsmithRunID(ctx, rootSpan)

	decisionCh := routeRequestAsync(ctx, query, routeScope{SingleDoc: true, FollowUp: hist.isFollowUp(), About: hist.About != nil})

	// Fetch document metadata early to provide context for query rewriting.
	// Loaded once: the rewrite uses it for context, the answer for its abstract.
	doc, docErr := db.GetDocument(docID)
	docCtx := ""
	if docErr == nil && doc != nil {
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
	emitStage(emit, "rewrite", "running")
	plan := planQueries(ctx, id, query, hist, docCtx)
	emitStage(emit, "rewrite", "done")
	hist.Standalone, hist.FollowUp = plan.standalone, plan.followUp
	settleAbout(ctx, &hist, userID, CollectionScope{DocIDs: []string{docID}})
	ctx = withAnswerEffort(ctx, effortFor(plan.intent))
	searchQuery, rewrittenQueries := plan.searchQuery, singleDocQueries(plan)
	primaryRewritten := rewrittenQueries[0]

	// 2. Retrieve relevant chunks from the single document, unless the
	// question only reworks the previous answer, whose passages are reused.
	emitStage(emit, "search", "running")
	metrics := &pipelineMetrics{}
	var rerankDegraded bool
	sources := reusedSingleDocSources(ctx, plan, hist, userID, docID)
	reused := len(sources) > 0
	strategy := "reuse"
	if !reused {
		strategy = "standard"
		var err error
		sources, err = singleDocSearch(ctx, rewrittenQueries, docID, userID)
		if err != nil {
			logging.Ctx(ctx).Errorf("[conversation %s] single doc search error: %v", id, err)
			rootSpan.SetStatus(codes.Error, err.Error())
			return nil, fmt.Errorf("single doc search: %w", err)
		}
		metrics.NumCandidates = len(sources)
	}
	emitStage(emit, "search", "done")

	// 2b. Rerank candidates and trim to SingleDocTopK.
	emitStage(emit, "rerank", "running")
	if !reused {
		var err error
		sources, rerankDegraded, err = rerankSources(ctx, searchQuery, sources, singleDocTopK, 0, metrics)
		if err != nil {
			logging.Ctx(ctx).Errorf("[conversation %s] rerank error: %v", id, err)
			rootSpan.SetStatus(codes.Error, err.Error())
			return nil, fmt.Errorf("rerank: %w", err)
		}
		if rerankDegraded {
			emitWarning(emit, rerankDegradedMessage)
		}
		sources = demoteNoiseSections(sources, searchQuery)
	}
	emitStage(emit, "rerank", "done")
	if !reused {
		persistRAGMetrics(metrics, userID, id, "single_doc")
	}
	rootSpan.SetAttributes(attribute.String("rag.retrieval.strategy", strategy))
	stats := statsFrom(ctx)
	stats.recordRetrieval("single_doc", rewrittenQueries, metrics, rerankDegraded)
	stats.recordPlan(plan, strategy)
	stats.recordContext(len(sources))

	var first firstSearch
	if !reused {
		first = firstSearchOf(sources, rerankDegraded)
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

	// 3. Prefer author-written abstract over generated summary.
	docSummary := ""
	if docErr == nil && doc != nil && doc.Abstract != "" {
		docSummary = doc.Abstract
	} else {
		if s, sumErr := db.GetDocumentSummary(docID); sumErr == nil {
			docSummary = s
		} else {
			logging.Ctx(ctx).Warnf("[conversation %s] failed to fetch doc summary (continuing): %v", id, sumErr)
		}
	}

	sources = attachFigures(ctx, figureQuestion(query, hist), sources, false)

	// Emit sources so the frontend can display them while the answer generates.
	emitSources(emit, sources)

	// 4. Streaming answer generation with single-doc optimised prompt.
	emitStage(emit, "generating", "running")
	neighbors := fetchNeighborChunks(ctx, userID, sources)
	messages, contextStr := buildSingleDocAnswerMessages(query, sources, docSummary, neighbors, hist)
	messages = withAboutImage(ctx, messages, singleDocAnswerModel, hist, sources)

	var answer *CitedAnswer
	var fullJSON string
	if selfCritique {
		// Self-critique: generate the draft without streaming it, refine it
		// through the iterative critique loop (which may retrieve additional
		// chunks from the paper), then replay the final answer through the
		// standard SSE events. The parsed draft is the fallback if the loop
		// output is unusable.
		draftJSON, draftErr := generateDraftAnswer(ctx, messages, singleDocAnswerModel, sources)
		if draftErr != nil {
			rootSpan.SetStatus(codes.Error, draftErr.Error())
			return nil, fmt.Errorf("draft answer: %w", draftErr)
		}
		var draft CitedAnswer
		if err := json.Unmarshal([]byte(draftJSON), &draft); err != nil {
			rootSpan.SetStatus(codes.Error, "failed to parse draft answer")
			return nil, fmt.Errorf("parse draft answer: %w", err)
		}
		emitDraftPreview(emit, &draft)
		emitStage(emit, "critique", "running")
		var finalJSON string
		finalJSON, sources, neighbors = runCritiqueLoop(ctx, hist.resolvedQuery(query), draftJSON, sources, nil, neighbors, critiqueLoopDeps{
			userID:         userID,
			model:          singleDocAnswerModel,
			includeBiblio:  false,
			retrieve:       singleDocCritiqueRetriever(docID, userID),
			onIteration:    func(iter int) { emitCritiqueProgress(emit, iter) },
			onSourcesGrown: func(all []Source) { emitSources(emit, all) },
		})

		answer = &draft
		rawJSON := draftJSON
		var final CitedAnswer
		if err := json.Unmarshal([]byte(finalJSON), &final); err != nil {
			logging.Ctx(ctx).Warnf("[conversation %s] self-critique final answer unparsable, falling back to draft: %v", id, err)
			rootSpan.SetAttributes(attribute.Bool("rag.self_critique.degraded", true))
		} else {
			answer, rawJSON = &final, finalJSON
		}
		answer = groundCritiquedAnswer(ctx, rootSpan, answer, rawJSON, sources, neighbors, func(raw string, c citationCounts, g groundingCounts) *CitedAnswer {
			// The loop may have added excerpts the first prompt did not
			// show: the repair is shown the ones the answer's indices
			// refer to.
			msgs, _ := buildSingleDocAnswerMessages(query, sources, docSummary, neighbors, hist)
			msgs = withAboutImage(ctx, msgs, singleDocAnswerModel, hist, sources)
			repaired, _ := repairGrounding(ctx, rootSpan, msgs, singleDocAnswerModel, raw, c, g, sources, neighbors)
			return repaired
		})
		if answer == nil {
			return unansweredReply(ctx, rootSpan, id, query, traceUUID, hist.resolvedQuery(query), basisExcerpts, firstSearch{}, notGroundedError(rawJSON)), nil
		}
		emitParsedAnswer(answer, emit)
		emitStage(emit, "critique", "done")
		answerBytes, _ := json.Marshal(answer)
		fullJSON = string(answerBytes)
	} else {
		// Each part is shown as soon as its quotes verify (see partVerifier).
		var err error
		answer, fullJSON, err = streamVerifiedAnswer(ctx, messages, singleDocAnswerModel, sources, neighbors, emit, rootSpan)
		if errors.Is(err, errAnswerNotGrounded) {
			return unansweredReply(ctx, rootSpan, id, query, traceUUID, hist.resolvedQuery(query), basisExcerpts, firstSearch{}, err), nil
		}
		if err != nil {
			return nil, err
		}
	}
	// The final pass (integrity.go) on the saved answer.
	next := startNextQuestions(ctx, query, hist, answer, sources)
	answer = finalizeAnswer(ctx, hist.resolvedQuery(query), answer, sources, nil, nil)
	answer = settleNotStated(answer, basisExcerpts, query, hist.resolvedQuery(query))
	answer = next.addTo(ctx, answer)
	emitStage(emit, "generating", "done")

	answerJSON, err := json.Marshal(answer)
	if err != nil {
		rootSpan.SetStatus(codes.Error, "failed to marshal cited answer")
		return nil, fmt.Errorf("marshal cited answer: %w", err)
	}

	rootSpan.SetAttributes(
		tracing.LLMContentAttr(ctx, "gen_ai.completion", fullJSON),
		tracing.SensitiveAttr(ctx, "rag.rewritten_queries", strings.Join(rewrittenQueries, "\n")),
		attribute.Int("rag.context_sources", len(sources)),
		attribute.Int("rag.context_length", len(contextStr)),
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

// traceFirstText records on a pipeline's root span when the reader first saw
// answer text (rag.first_text_ms: provisional or verified) and when the first
// verified part was shown (rag.first_verified_ms), in ms from the span's
// start, so traces can be filtered on what the reader waits for.
func traceFirstText(span oteltrace.Span, emit func(SSEEvent)) func(SSEEvent) {
	start := time.Now()
	var text, verified sync.Once
	return func(ev SSEEvent) {
		switch ev.Event {
		case "tldr_pending", "part_pending", "tldr", "markdown_delta":
			text.Do(func() { span.SetAttributes(attribute.Int64("rag.first_text_ms", time.Since(start).Milliseconds())) })
			if ev.Event == "markdown_delta" {
				verified.Do(func() { span.SetAttributes(attribute.Int64("rag.first_verified_ms", time.Since(start).Milliseconds())) })
			}
		}
		emit(ev)
	}
}
