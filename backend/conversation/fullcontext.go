package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/llm"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/rag"
	"github.com/Jumpst3r/amberglow/backend/tracing"
)

// Full-text answering.
//
// When a question is scoped to a handful of short papers, retrieval is the
// wrong tool: the papers fit in the answer model's context outright, and
// reading them whole removes every way retrieval can miss — a passage the
// rewritten queries did not reach, a table the reranker scored low, a "does
// the paper discuss X?" that a top-K sample cannot answer in the negative.
//
// The papers' chunks are laid out in reading order as consecutive [Source N]
// blocks, so everything downstream of the prompt is unchanged: the model cites
// source_index + an exact quote, verifyCitations checks each quote against its
// block, grounding (groundAnswerCounts) drops uncited prose, and the client opens the PDF at the
// cited chunk's page with the quote highlighted. The only difference the reader
// sees is that the answer arrives without the search and ranking steps.
//
// After the answer is verified, the source list is cut down to the blocks the
// answer actually cites (renumbered), so the sources panel lists evidence, not
// an entire paper's worth of chunks.

const (
	// fullContextMaxDocs is the most papers a question may name and still be
	// answered from their full text.
	fullContextMaxDocs = 3
	// fullContextMaxPages bounds the papers' combined length.
	fullContextMaxPages = 50
	// fullContextMaxChars is a backstop on the text actually loaded, for a
	// paper whose page count understates it (dense two-column pages, or a
	// page_count that was never recorded correctly). ~120k tokens.
	fullContextMaxChars = 480_000
)

// Fitting full-text mode into a known context window (llm.ContextTokens:
// LLM_CONTEXT_TOKENS, or what Ollama reports). The papers' text is estimated
// at fullContextCharsPerToken characters a token, plus
// fullContextBlockOverheadChars for each [Source N] block's header and
// markers. Out of the window, fullContextReserveTokens (the ~4k-token system
// prompt and contract, the question, the conversation so far, the papers'
// headers) and a further fullContextReserveShare of the window (the answer,
// and a reasoning model's thinking, which share the window with the prompt)
// are kept free. A 32k window so leaves ~18k tokens, about 63k characters or
// a dozen pages; a 128k one is capped by fullContextMaxChars as before.
// Papers that do not fit are answered through retrieval instead.
const (
	fullContextCharsPerToken      = 3.5
	fullContextBlockOverheadChars = 80
	fullContextReserveTokens      = 8192
	fullContextReserveShare       = 0.2
)

// fullContextFits reports whether papers with textChars characters of text in
// blocks chunks fit full-text mode, in a context window of contextTokens (0:
// unknown, when only fullContextMaxChars applies).
func fullContextFits(textChars, blocks, contextTokens int) bool {
	if textChars > fullContextMaxChars {
		return false
	}
	if contextTokens <= 0 {
		return true
	}
	budget := float64(contextTokens)*(1-fullContextReserveShare) - fullContextReserveTokens
	need := float64(textChars+blocks*fullContextBlockOverheadChars) / fullContextCharsPerToken
	return need <= budget
}

// fullContextAppendix is appended to the multi-paper contract when the context
// is the papers' full text rather than a retrieval sample. It narrows two
// contract rules that assume retrieval, and nothing else.
const fullContextAppendix = `## Full-text mode

For this question the sources are not a retrieval sample. They are the complete text of every paper in scope, in reading order, split into consecutive numbered [Source N] blocks under each paper's [Paper K] header. There are no [context before] / [context after] blocks: each [Source N] block is the [primary] block, and its neighbours are the blocks numbered either side of it.

Because each paper is here in full, an absence is informative: if a paper does not discuss what the question asks, you may say so plainly instead of saying the sources are incomplete. Cite the specific block each quote is copied from, and keep a quote within one block — a sentence that runs across a block boundary should be quoted from whichever block holds most of it, trimmed to that block.

Most blocks will not bear on the question. "Draw on every source that carries relevant material" means every relevant block, not every block.`

// fullContextDocs returns the papers a request is scoped to when it can be
// answered from their full text, or nil when it should go through retrieval.
//
// Eligible: one to fullContextMaxDocs papers and nothing else (no collection,
// which could hold any number of papers), every paper processed, with known
// page counts summing to at most fullContextMaxPages.
func fullContextDocs(docID string, scope CollectionScope) []*db.Document {
	var ids []string
	switch {
	case docID != "":
		ids = []string{docID}
	case len(scope.IDs) == 0 && len(scope.Names) == 0 && len(scope.DocIDs) > 0:
		ids = scope.DocIDs
	default:
		return nil
	}
	if len(ids) > fullContextMaxDocs {
		return nil
	}
	docs := make([]*db.Document, 0, len(ids))
	pages := 0
	for _, id := range ids {
		doc, err := db.GetDocument(id)
		if err != nil || doc == nil || doc.PageCount <= 0 || doc.ChunkCount <= 0 {
			return nil
		}
		pages += doc.PageCount
		docs = append(docs, doc)
	}
	if pages > fullContextMaxPages {
		return nil
	}
	return docs
}

// loadFullContextSources reads every chunk of each paper, in paper order and
// then reading order, as the answer's source list. It fails — sending the
// caller back to retrieval — when a paper has no chunks yet or the combined
// text is larger than its page count promised or than the answer model's
// context window holds (fullContextFits).
func loadFullContextSources(ctx context.Context, userID string, docs []*db.Document) ([]Source, error) {
	var sources []Source
	total := 0
	window := llm.ContextTokens()
	for _, doc := range docs {
		chunks, err := rag.FetchDocChunks(ctx, userID, doc.ID)
		if err != nil {
			return nil, err
		}
		if len(chunks) == 0 {
			return nil, fmt.Errorf("paper %s has no indexed text", doc.ID)
		}
		for _, c := range chunks {
			total += len(c.Text)
			if !fullContextFits(total, len(sources)+1, window) {
				if window > 0 {
					return nil, fmt.Errorf("papers exceed the full-text budget of a %d-token context window", window)
				}
				return nil, fmt.Errorf("papers exceed the full-text budget (%d chars)", fullContextMaxChars)
			}
			src := sourceFromResult(c)
			src.DocID = doc.ID
			src.Score = 1
			sources = append(sources, src)
		}
	}
	return sources, nil
}

// buildFullContextAnswerMessages is buildAnswerMessages for full-text mode:
// the same persona and contract (so the JSON shape, quote discipline and
// per-paper attribution are identical), plus fullContextAppendix.
func buildFullContextAnswerMessages(originalQuery string, sources []Source, overviewMap map[string]db.DocumentOverview, hist answerHistory, guidance ...string) ([]llm.Message, string) {
	contextStr := formatSourceBlocksGrouped(sources, overviewMap, nil, true)
	systemContent := answerPersonaPrompt + answerContractFor(true) + "\n\n" + fullContextAppendix + promptAppendices() + figureGuidance(sources) + guidanceSections(guidance)
	return []llm.Message{
		{Role: "system", Content: systemContent},
		{Role: "user", Content: fmt.Sprintf("## Full Text of the Papers\n\n%s\n\n%s", contextStr, hist.questionSection(originalQuery))},
	}, contextStr
}

// pruneToCitedSources keeps only the sources the answer cites or shows
// (AnswerPart.Figures), ordered by first use, and rewrites every number of
// them to match. Called after
// verification, so every remaining reference points at a real source.
func pruneToCitedSources(answer *CitedAnswer, sources []Source) []Source {
	if answer == nil {
		return nil
	}
	newIndex := make(map[int]int) // old 1-based -> new 1-based
	var kept []Source
	keep := func(old int) int {
		n, ok := newIndex[old]
		if !ok {
			kept = append(kept, sources[old-1])
			n = len(kept)
			newIndex[old] = n
		}
		return n
	}
	for pi := range answer.Parts {
		refs := answer.Parts[pi].References
		for ri := range refs {
			old := refs[ri].SourceIndex
			if old < 1 || old > len(sources) {
				continue
			}
			refs[ri].SourceIndex = keep(old)
		}
		figures := answer.Parts[pi].Figures
		for fi, old := range figures {
			if old >= 1 && old <= len(sources) {
				figures[fi] = keep(old)
			}
		}
	}
	return kept
}

// RunPipelineFullContextStream answers a question from the full text of a
// few short papers instead of from retrieved passages. It emits the same SSE
// events as RunPipelineStream (with a "read" stage in place of rewrite /
// search / rerank), and returns errFullContextUnavailable — before emitting
// anything but the contextualize stage — when the papers cannot be loaded, so
// the caller can fall back to retrieval.
func RunPipelineFullContextStream(ctx context.Context, id, query, userID string, docs []*db.Document, hist answerHistory, selfCritique bool, emit func(SSEEvent)) (*createResponse, error) {
	tracer := tracing.Tracer()
	ctx, rootSpan := tracer.Start(ctx, "rag.full_context_pipeline")
	ctx = tracing.WithRAGDetailSampling(ctx)
	defer rootSpan.End()
	emit = traceFirstText(rootSpan, emit)

	docIDs := make([]string, len(docs))
	pages := 0
	for i, d := range docs {
		docIDs[i] = d.ID
		pages += d.PageCount
	}
	rootSpan.SetAttributes(conversationAttrs(ctx, id)...)
	rootSpan.SetAttributes(
		attribute.String("gen_ai.operation.name", "chat"),
		tracing.LLMContentAttr(ctx, "gen_ai.prompt", query),
		attribute.Int("rag.full_context.docs", len(docs)),
		attribute.Int("rag.full_context.pages", pages),
		attribute.Bool("rag.self_critique", selfCritique),
	)
	traceUUID := langsmithRunID(ctx, rootSpan)

	// The guard reads the question while the papers load: a first question
	// has no plan, so the answer waits on nothing else.
	decisionCh := routeRequestAsync(ctx, query, routeScope{SingleDoc: len(docs) == 1, Collection: len(docs) > 1, Papers: true, FollowUp: hist.isFollowUp(), About: hist.About != nil})

	// Load the papers before anything is shown: if that fails, the caller
	// can run retrieval instead without the reader seeing a restart.
	sources, err := loadFullContextSources(ctx, userID, docs)
	if err != nil {
		logging.Ctx(ctx).Warnf("[conversation %s] full-text load failed, falling back to retrieval: %v", id, err)
		rootSpan.SetAttributes(attribute.String("rag.full_context.fallback", err.Error()))
		return nil, fmt.Errorf("%w: %v", errFullContextUnavailable, err)
	}

	statsFrom(ctx).recordFullContext(len(docs))

	// Nothing is retrieved here, so a first question needs no plan. A
	// follow-up is planned for its standalone reading and its relation to
	// the conversation (a reformat is then answered as one), and its intent
	// sets the answer's effort.
	// The papers' overviews are read meanwhile.
	type overviews struct {
		m   map[string]db.DocumentOverview
		err error
	}
	overviewCh := make(chan overviews, 1)
	go func() {
		m, err := db.GetDocumentOverviews(docIDs)
		overviewCh <- overviews{m, err}
	}()
	if hist.isFollowUp() {
		emitStage(emit, "contextualize", "running")
		plan := planFollowUp(ctx, id, query, hist)
		hist.Standalone, hist.FollowUp = plan.standalone, plan.followUp
		ctx = withAnswerEffort(ctx, effortFor(plan.intent))
		statsFrom(ctx).recordPlan(plan, "full_text")
		emitStage(emit, "contextualize", "done")
	}
	settleAbout(ctx, &hist, userID, CollectionScope{DocIDs: docIDs})

	emitStage(emit, "read", "running")
	ov := <-overviewCh
	overviewMap, oerr := ov.m, ov.err
	if oerr != nil {
		logging.Ctx(ctx).Warnf("[conversation %s] failed to fetch doc overviews (continuing without): %v", id, oerr)
		overviewMap = nil
	}
	emitStage(emit, "read", "done")

	// Nothing was searched, so there is no first search to override a
	// "clarify" with.
	if reply := policyReply(ctx, rootSpan, id, query, traceUUID, <-decisionCh, firstSearch{}, sources); reply != nil {
		return reply, nil
	}

	// A passage's sources are here already, as part of the papers' text.
	if hist.About != nil && hist.About.Figure != "" {
		sources = withAboutSources(hist, sources)
	}
	sources = attachFigures(ctx, figureQuestion(query, hist), sources, true)

	emitStage(emit, "generating", "running")
	messages, contextStr := buildFullContextAnswerMessages(query, sources, overviewMap, hist)
	messages = withAboutImage(ctx, messages, answerModel, hist, sources)
	rootSpan.SetAttributes(
		attribute.Int("rag.context_sources", len(sources)),
		attribute.Int("rag.context_length", len(contextStr)),
	)

	var answer *CitedAnswer
	var rawJSON string // the answer as the model wrote it
	basis := basisFullPaper
	if len(docs) > 1 {
		basis = basisFullTexts
	}
	var pending *pendingText
	if selfCritique {
		draftJSON, derr := generateDraftAnswer(ctx, messages, answerModel, sources)
		if derr != nil {
			rootSpan.SetStatus(codes.Error, derr.Error())
			return nil, fmt.Errorf("draft answer: %w", derr)
		}
		var draft CitedAnswer
		if err := json.Unmarshal([]byte(draftJSON), &draft); err != nil {
			rootSpan.SetStatus(codes.Error, "failed to parse draft answer")
			return nil, fmt.Errorf("parse draft answer: %w", err)
		}
		emitStage(emit, "critique", "running")
		// No retriever: the papers are already here in full, so the loop
		// reviews and revises against them without searching.
		finalJSON, _, _ := runCritiqueLoop(ctx, hist.resolvedQuery(query), draftJSON, sources, overviewMap, nil, critiqueLoopDeps{
			userID:        userID,
			model:         answerModel,
			includeBiblio: true,
			onIteration:   func(iter int) { emitCritiqueProgress(emit, iter) },
		})
		answer, rawJSON = &draft, draftJSON
		var final CitedAnswer
		if err := json.Unmarshal([]byte(finalJSON), &final); err != nil {
			logging.Ctx(ctx).Warnf("[conversation %s] self-critique final answer unparsable, falling back to draft: %v", id, err)
			rootSpan.SetAttributes(attribute.Bool("rag.self_critique.degraded", true))
		} else {
			answer, rawJSON = &final, finalJSON
		}
	} else {
		deltaCh, _ := llm.ChatCompletionStreamWithModel(ctx, messages, answerModel,
			llm.WithResponseFormat(answerSchemaFor(sources)),
			llm.WithReasoningEffort(answerEffort(ctx)),
		)
		// Shown as it is written, provisionally (pendingText): the verified
		// answer replaces it once the whole of it has been checked below.
		// Parts cannot be released one at a time here, since their source
		// numbers refer to every passage of the papers and are renumbered to
		// the cited ones only at the end.
		pending = &pendingText{emit: emit}
		emitter := &StructuredStreamEmitter{OnTLDR: pending.tldr, OnMarkdownDelta: pending.delta}
		var streamErr error
		for delta := range deltaCh {
			if delta.Err != nil {
				streamErr = delta.Err
				break
			}
			if delta.Done {
				break
			}
			emitter.Write(delta.Content)
			pending.flush()
		}
		if streamErr != nil {
			pending.reset("answer")
			rootSpan.SetStatus(codes.Error, streamErr.Error())
			return nil, streamErr
		}
		rawJSON = emitter.FullJSON()
		var perr error
		answer, perr = emitter.ParsedAnswer()
		if perr != nil {
			pending.reset("answer")
			rootSpan.SetStatus(codes.Error, "failed to parse structured answer")
			return nil, fmt.Errorf("parse structured answer: %w", perr)
		}
	}

	stats := statsFrom(ctx)
	counts := verifyCitations(answer, sources, nil, rootSpan)
	stats.recordCitations(counts)
	verifyNumericClaims(answer, sources, nil, rootSpan)
	if ok, grounding := groundAnswerCounts(answer); !ok {
		// The draft failed: take it back before a repair, or the refusal.
		if pending != nil {
			pending.reset("answer")
		}
		recordGroundingCounts(ctx, rootSpan, grounding)
		var repaired *CitedAnswer
		if !selfCritique {
			repaired, _ = repairGrounding(ctx, rootSpan, messages, answerModel, rawJSON, counts, grounding, sources, nil)
		}
		if repaired == nil {
			return unansweredReply(ctx, rootSpan, id, query, traceUUID, hist.resolvedQuery(query), basis, firstSearch{}, notGroundedError(rawJSON)), nil
		}
		answer = repaired
	} else {
		recordGroundingCounts(ctx, rootSpan, grounding)
	}
	settleFigures(answer, sources)
	answer = settleNotStated(answer, basis, query, hist.resolvedQuery(query))
	cited := pruneToCitedSources(answer, sources)
	stats.recordContext(len(sources))
	rootSpan.SetAttributes(attribute.Int("rag.full_context.cited_sources", len(cited)))

	next := startNextQuestions(ctx, query, hist, answer, cited)
	emitSources(emit, cited)
	emitParsedAnswer(answer, emit)
	answer = next.addTo(ctx, answer)
	if selfCritique {
		emitStage(emit, "critique", "done")
	}
	emitStage(emit, "generating", "done")

	answerJSON, err := json.Marshal(answer)
	if err != nil {
		rootSpan.SetStatus(codes.Error, "failed to marshal cited answer")
		return nil, fmt.Errorf("marshal cited answer: %w", err)
	}
	rootSpan.SetAttributes(tracing.LLMContentAttr(ctx, "gen_ai.completion", string(answerJSON)))
	rootSpan.SetStatus(codes.Ok, "")

	return &createResponse{
		ID:               id,
		Query:            query,
		Status:           "grounded",
		StructuredAnswer: string(answerJSON),
		Sources:          cited,
		TraceID:          traceUUID,
	}, nil
}

// errFullContextUnavailable means the papers could not be read whole; the
// caller answers through retrieval instead.
var errFullContextUnavailable = errors.New("full-text answering unavailable")
