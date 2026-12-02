package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/rag"
	"github.com/Jumpst3r/amberglow/backend/tracing"
)

// SSEEvent represents a server-sent event emitted by the streaming pipeline.
type SSEEvent struct {
	Event string // "stage", "sources", "tldr", "markdown_delta", "part_end", "warning", "done", "error"
	Data  string // JSON-encoded payload
}

// rerankDegradedMessage is shown as a non-fatal banner when reranking is
// unavailable and results fall back to retrieval order.
const rerankDegradedMessage = "Reranking was temporarily unavailable, so results are shown in their original retrieval order and may be less precisely ranked."

// RunPipelineStream executes the full RAG pipeline, emitting SSE events via
// the emit callback as each stage completes and as answer chunks arrive.
// When selfCritique is true, a non-streamed draft answer is generated first,
// then an extended-reasoning revision pass reviews it against the sources and
// streams the final answer (SSE stage "critique").
func RunPipelineStream(ctx context.Context, id, query, userID string, scope CollectionScope, previousQuery, previousTLDR string, selfCritique bool, emit func(SSEEvent)) (*createResponse, error) {
	tracer := tracing.Tracer()

	ctx, rootSpan := tracer.Start(ctx, "rag.pipeline")
	ctx = tracing.WithRAGDetailSampling(ctx)
	ctx = withOverviewCache(ctx)
	defer func() {
		rootSpan.End()
	}()
	rootSpan.SetAttributes(
		attribute.String("gen_ai.operation.name", "chat"),
		attribute.String("conversation.id", id),
		tracing.LLMContentAttr(ctx, "gen_ai.prompt", query),
		attribute.Bool("rag.self_critique", selfCritique),
	)

	spanHex := rootSpan.SpanContext().SpanID().String()
	traceUUID := fmt.Sprintf("00000000-0000-0000-%s-%s",
		spanHex[0:4], spanHex[4:16])

	decisionCh := routeRequestAsync(ctx, query, routeScope{Collection: !scope.Empty(), FollowUp: previousQuery != ""})

	// 0-1. Resolve a follow-up into a standalone question and write the
	// search variants, in one light-model call.
	hist := answerHistory{PreviousQuery: previousQuery, PreviousTLDR: previousTLDR}
	emitStage(emit, "rewrite", "running")
	qs := prepareQueries(ctx, id, query, previousQuery, previousTLDR, scope.PromptContext())
	emitStage(emit, "rewrite", "done")
	searchQuery, rewrittenQueries := qs.searchQuery, qs.queries
	hist.Standalone = qs.standalone

	primaryRewritten := rewrittenQueries[0]

	metrics := &pipelineMetrics{}

	// 3. Multi-query retrieval.
	emitStage(emit, "search", "running")
	sources, err := multiQuerySearch(ctx, rewrittenQueries, userID, scope, metrics)
	if err != nil {
		logging.Ctx(ctx).Errorf("[conversation %s] vector search error: %v", id, err)
		rootSpan.SetStatus(codes.Error, err.Error())
		return nil, fmt.Errorf("vector search: %w", err)
	}

	emitStage(emit, "search", "done")

	// 4. Rerank + diversify.
	emitStage(emit, "rerank", "running")
	// Rerank against the natural-language question, not the keyword variant.
	// The Cohere reranker is a cross-encoder trained on question/passage pairs:
	// scoring a bag of keywords ("BERT MLM token masking") both ranks worse and
	// depresses the absolute relevance scores the threshold filter reads.
	sources, rerankDegraded, err := rerankSources(ctx, searchQuery, sources, rerankTopK, rerankTopK, metrics)
	if err != nil {
		logging.Ctx(ctx).Errorf("[conversation %s] rerank error: %v", id, err)
		rootSpan.SetStatus(codes.Error, err.Error())
		return nil, fmt.Errorf("rerank: %w", err)
	}
	if rerankDegraded {
		emitWarning(emit, rerankDegradedMessage)
	}
	sources = demoteNoiseSections(sources)
	sources = diversifyTopK(sources, rerankTopK, maxChunksPerDoc)
	emitStage(emit, "rerank", "done")

	persistRAGMetrics(metrics, userID, id, "multi_doc")
	stats := statsFrom(ctx)
	stats.recordRetrieval("multi_doc", rewrittenQueries, metrics, rerankDegraded)
	stats.recordContext(len(sources))

	decision := <-decisionCh
	rootSpan.SetAttributes(attribute.String("rag.policy.decision", string(decision)))
	if decision != RequestAllow {
		return guardedResponse(id, query, traceUUID, decision), nil
	}
	if !hasSufficientEvidence(sources, rerankDegraded) {
		rootSpan.SetAttributes(attribute.Bool("rag.evidence_sufficient", false))
		return guardedResponse(id, query, traceUUID, RequestAllow), nil
	}
	rootSpan.SetAttributes(attribute.Bool("rag.evidence_sufficient", true))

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
		defer logging.Recover(ctx, "conversation.RunPipelineStream")
		defer wg.Done()
		neighbors = fetchNeighborChunks(ctx, userID, sources)
	}()
	overviewMap, err = documentOverviews(ctx, docIDs)
	if err != nil {
		logging.Ctx(ctx).Warnf("[conversation %s] failed to fetch doc overviews (continuing without): %v", id, err)
		overviewMap = nil
	}
	wg.Wait()

	// 5. Streaming answer generation. Self-critique may retrieve additional
	// chunks mid-loop, so the final source list comes back from generation.
	emitStage(emit, "generating", "running")
	_, answerJSON, sources, err := generateAnswerStream(ctx, query, hist, userID, scope, sources, overviewMap, neighbors, selfCritique, emit)
	if err != nil {
		if errors.Is(err, errAnswerNotGrounded) {
			return ungroundedResponse(id, query, traceUUID), nil
		}
		logging.Ctx(ctx).Errorf("[conversation %s] answer generation error: %v", id, err)
		rootSpan.SetStatus(codes.Error, err.Error())
		return nil, fmt.Errorf("answer generation: %w", err)
	}
	emitStage(emit, "generating", "done")

	rootSpan.SetAttributes(
		tracing.LLMContentAttr(ctx, "gen_ai.completion", answerJSON),
		tracing.SensitiveAttr(ctx, "rag.rewritten_queries", strings.Join(rewrittenQueries, "\n")),
	)
	rootSpan.SetStatus(codes.Ok, "")

	return &createResponse{
		ID:               id,
		Query:            query,
		Status:           "grounded",
		RewrittenQuery:   primaryRewritten,
		StructuredAnswer: answerJSON,
		Sources:          sources,
		TraceID:          traceUUID,
	}, nil
}

// generateAnswerStream produces the streamed answer for the multi-doc
// pipeline. With selfCritique enabled the draft goes through the iterative
// critique loop instead of live streaming (the final pass is not known until
// the loop exits), and the returned source list reflects any chunks the loop
// retrieved.
func generateAnswerStream(ctx context.Context, originalQuery string, hist answerHistory, userID string, scope CollectionScope, sources []Source, overviewMap map[string]db.DocumentOverview, neighbors map[string]*rag.NeighborChunk, selfCritique bool, emit func(SSEEvent)) (*CitedAnswer, string, []Source, error) {
	tracer := tracing.Tracer()
	ctx, span := tracer.Start(ctx, "rag.answer_generation",
		traceAttrs("chat", "answer_generation"))
	defer span.End()

	messages, contextStr := buildAnswerMessages(originalQuery, sources, overviewMap, neighbors, hist)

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
		draftJSON, err := generateDraftAnswer(ctx, messages, answerModel)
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

		answer := &draft
		var final CitedAnswer
		if err := json.Unmarshal([]byte(finalJSON), &final); err != nil {
			logging.Ctx(ctx).Warnf("[self_critique] final answer unparsable, falling back to draft: %v", err)
			span.SetAttributes(attribute.Bool("rag.self_critique.degraded", true))
		} else {
			answer = &final
		}
		statsFrom(ctx).recordCitations(verifyCitations(answer, sources, neighbors, span))
		verifyNumericClaims(answer, sources, neighbors, span)
		if !groundAnswerCtx(ctx, span, answer) {
			span.SetStatus(codes.Error, errAnswerNotGrounded.Error())
			return nil, "", sources, errAnswerNotGrounded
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
// When selfCritique is true the draft answer is generated without streaming
// and an extended-reasoning revision pass streams the final answer.
func RunPipelineSingleDocStream(ctx context.Context, id, query, userID, docID string, previousQuery, previousTLDR string, selfCritique bool, emit func(SSEEvent)) (*createResponse, error) {
	tracer := tracing.Tracer()

	ctx, rootSpan := tracer.Start(ctx, "rag.single_doc_pipeline")
	ctx = tracing.WithRAGDetailSampling(ctx)
	defer func() {
		rootSpan.End()
	}()
	rootSpan.SetAttributes(
		attribute.String("gen_ai.operation.name", "chat"),
		attribute.String("conversation.id", id),
		tracing.LLMContentAttr(ctx, "gen_ai.prompt", query),
		attribute.String("rag.doc_id", docID),
		attribute.Bool("rag.self_critique", selfCritique),
	)

	spanHex := rootSpan.SpanContext().SpanID().String()
	traceUUID := fmt.Sprintf("00000000-0000-0000-%s-%s", spanHex[0:4], spanHex[4:16])

	decisionCh := routeRequestAsync(ctx, query, routeScope{SingleDoc: true, FollowUp: previousQuery != ""})

	hist := answerHistory{PreviousQuery: previousQuery, PreviousTLDR: previousTLDR}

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

	// 1. Resolve a follow-up and write the search variants (one call).
	emitStage(emit, "rewrite", "running")
	qs := prepareQueries(ctx, id, query, previousQuery, previousTLDR, docCtx)
	emitStage(emit, "rewrite", "done")
	searchQuery, rewrittenQueries := qs.searchQuery, qs.queries
	hist.Standalone = qs.standalone

	primaryRewritten := rewrittenQueries[0]

	// 2. Retrieve relevant chunks from the single document.
	emitStage(emit, "search", "running")
	sources, err := singleDocSearch(ctx, rewrittenQueries, docID, userID)
	if err != nil {
		logging.Ctx(ctx).Errorf("[conversation %s] single doc search error: %v", id, err)
		rootSpan.SetStatus(codes.Error, err.Error())
		return nil, fmt.Errorf("single doc search: %w", err)
	}

	emitStage(emit, "search", "done")

	// 2b. Rerank candidates and trim to SingleDocTopK.
	emitStage(emit, "rerank", "running")
	metrics := &pipelineMetrics{NumCandidates: len(sources)}
	// Rerank against the natural-language question, not the keyword variant.
	// The Cohere reranker is a cross-encoder trained on question/passage pairs:
	// scoring a bag of keywords ("BERT MLM token masking") both ranks worse and
	// depresses the absolute relevance scores the threshold filter reads.
	sources, rerankDegraded, err := rerankSources(ctx, searchQuery, sources, singleDocTopK, 0, metrics)
	if err != nil {
		logging.Ctx(ctx).Errorf("[conversation %s] rerank error: %v", id, err)
		rootSpan.SetStatus(codes.Error, err.Error())
		return nil, fmt.Errorf("rerank: %w", err)
	}
	if rerankDegraded {
		emitWarning(emit, rerankDegradedMessage)
	}
	sources = demoteNoiseSections(sources)
	emitStage(emit, "rerank", "done")
	persistRAGMetrics(metrics, userID, id, "single_doc")
	stats := statsFrom(ctx)
	stats.recordRetrieval("single_doc", rewrittenQueries, metrics, rerankDegraded)
	stats.recordContext(len(sources))

	decision := <-decisionCh
	rootSpan.SetAttributes(attribute.String("rag.policy.decision", string(decision)))
	if decision != RequestAllow {
		return guardedResponse(id, query, traceUUID, decision), nil
	}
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

	// Emit sources so the frontend can display them while the answer generates.
	emitSources(emit, sources)

	// 4. Streaming answer generation with single-doc optimised prompt.
	emitStage(emit, "generating", "running")
	neighbors := fetchNeighborChunks(ctx, userID, sources)
	messages, contextStr := buildSingleDocAnswerMessages(query, sources, docSummary, neighbors, hist)

	var answer *CitedAnswer
	var fullJSON string
	if selfCritique {
		// Self-critique: generate the draft without streaming it, refine it
		// through the iterative critique loop (which may retrieve additional
		// chunks from the paper), then replay the final answer through the
		// standard SSE events. The parsed draft is the fallback if the loop
		// output is unusable.
		draftJSON, draftErr := generateDraftAnswer(ctx, messages, singleDocAnswerModel)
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
		var final CitedAnswer
		if err := json.Unmarshal([]byte(finalJSON), &final); err != nil {
			logging.Ctx(ctx).Warnf("[conversation %s] self-critique final answer unparsable, falling back to draft: %v", id, err)
			rootSpan.SetAttributes(attribute.Bool("rag.self_critique.degraded", true))
		} else {
			answer = &final
		}
		statsFrom(ctx).recordCitations(verifyCitations(answer, sources, neighbors, rootSpan))
		verifyNumericClaims(answer, sources, neighbors, rootSpan)
		if !groundAnswerCtx(ctx, rootSpan, answer) {
			rootSpan.SetStatus(codes.Error, errAnswerNotGrounded.Error())
			return ungroundedResponse(id, query, traceUUID), nil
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
			return ungroundedResponse(id, query, traceUUID), nil
		}
		if err != nil {
			return nil, err
		}
	}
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
