package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/llm"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/rag"
	"github.com/Jumpst3r/amberglow/backend/tracing"
)

// Self-critique is an inexpensive inspection. A full answer is generated only
// when the inspection identifies a defect or obtains new evidence.
const (
	critiqueInspectionModel           = "light"
	critiqueInspectionReasoningEffort = "low"
)

// Interactive self-critique gets one inspection and at most one retrieval
// round. It then performs one final revision if the draft needs changing.
const (
	// maxCritiqueIterations bounds inspection/retrieval rounds.
	maxCritiqueIterations = 1
	// maxCritiqueQueriesPerIteration bounds how many retrieval requests from a
	// single verdict are honored.
	maxCritiqueQueriesPerIteration = 3
	// maxCritiqueNewChunksPerIteration bounds how many new sources one
	// iteration may append to the context, keeping prompt growth in check.
	maxCritiqueNewChunksPerIteration = 4
)

// selfCritiquePrompt asks for a compact plan, never a replacement answer, so
// the full answer is written once, after any extra retrieval (reviseAnswer).
const selfCritiquePrompt = `You are a meticulous scientific reviewer inside a retrieval pipeline. Inspect the CURRENT answer against the retrieved sources and question.

Check grounding, exact citation quotes, numbers, coverage, attribution, and citation placement. Identify only material defects. If missing source material prevents a complete answer, request up to three targeted keyword retrieval queries.

Return ONLY this JSON object:
{"quality_sufficient": <bool>, "missing_information": ["<targeted retrieval query>", ...], "revision_instructions": ["<concise actionable correction>", ...]}

Set quality_sufficient true only when the current answer can be returned unchanged. Do not write a replacement answer, critique prose, or meta-commentary.`

// critiqueVerdict is the structured output of one inspection pass.
type critiqueVerdict struct {
	QualitySufficient    bool     `json:"quality_sufficient"`
	MissingInformation   []string `json:"missing_information"`
	RevisionInstructions []string `json:"revision_instructions"`
}

// critiqueVerdictSchema keeps the inspection response small so it cannot spend
// a full answer's worth of output tokens before the final revision.
var critiqueVerdictSchema = json.RawMessage(`{
  "type": "json_schema",
  "json_schema": {
    "name": "critique_verdict",
    "strict": true,
    "schema": {
      "type": "object",
      "properties": {
        "quality_sufficient": { "type": "boolean" },
        "missing_information": {
          "type": "array",
          "items": { "type": "string" }
        },
        "revision_instructions": {
          "type": "array",
          "items": { "type": "string" }
        }
      },
      "required": ["quality_sufficient", "missing_information", "revision_instructions"],
      "additionalProperties": false
    }
  }
}`)

// buildCritiqueMessages constructs the messages for one critique pass.
// contextStr is the formatted source blocks (possibly grown by earlier
// iterations); attemptedQueries lists retrieval requests already executed so
// the reviewer does not re-request material the corpus lacks.
func buildCritiqueMessages(originalQuery, contextStr, answerJSON string, attemptedQueries []string) []llm.Message {
	var b strings.Builder
	fmt.Fprintf(&b, "## Retrieved Sources\n\n%s\n\n## Question\n\n%s", contextStr, originalQuery)
	if len(attemptedQueries) > 0 {
		b.WriteString("\n\n## Previously requested searches (already executed)\n")
		for _, q := range attemptedQueries {
			fmt.Fprintf(&b, "- %s\n", q)
		}
	}
	fmt.Fprintf(&b, "\n## Current Answer (JSON)\n\n%s", answerJSON)
	return []llm.Message{
		{Role: "system", Content: selfCritiquePrompt},
		{Role: "user", Content: b.String()},
	}
}

// critiqueRetrieveFunc fetches candidate sources for the retrieval queries a
// critique pass requested. Implementations run the pipeline-appropriate search
// (multi-doc or single-doc) plus reranking; the loop dedupes the results
// against the sources already in context and caps how many are added.
type critiqueRetrieveFunc func(ctx context.Context, queries []string) ([]Source, error)

// multiDocCritiqueRetriever returns a critiqueRetrieveFunc backed by the
// multi-doc hybrid search across the user's collections.
func multiDocCritiqueRetriever(userID string, scope CollectionScope) critiqueRetrieveFunc {
	return func(ctx context.Context, queries []string) ([]Source, error) {
		candidates, err := multiQuerySearch(ctx, queries, userID, scope, nil)
		if err != nil {
			return nil, err
		}
		reranked, _, err := rerankSources(ctx, strings.Join(queries, "; "), candidates,
			maxCritiqueNewChunksPerIteration, maxCritiqueNewChunksPerIteration, nil)
		return reranked, err
	}
}

// singleDocCritiqueRetriever returns a critiqueRetrieveFunc scoped to one
// document, for the chat-with-paper pipelines.
func singleDocCritiqueRetriever(docID, userID string) critiqueRetrieveFunc {
	return func(ctx context.Context, queries []string) ([]Source, error) {
		candidates, err := singleDocSearch(ctx, queries, docID, userID)
		if err != nil {
			return nil, err
		}
		reranked, _, err := rerankSources(ctx, strings.Join(queries, "; "), candidates,
			maxCritiqueNewChunksPerIteration, maxCritiqueNewChunksPerIteration, nil)
		return reranked, err
	}
}

// critiqueLoopDeps carries the pipeline-specific pieces of the critique loop.
type critiqueLoopDeps struct {
	userID string
	model  string
	// includeBiblio mirrors formatSourceBlocksGrouped: true for multi-doc
	// (paper headers), false for single-doc.
	includeBiblio bool
	// retrieve executes the critique's retrieval requests. Nil disables
	// mid-loop retrieval (the loop then behaves as revise-until-sufficient).
	retrieve critiqueRetrieveFunc
	// onIteration, if non-nil, is called at the start of each pass (1-based).
	// Streaming callers use it to surface progress.
	onIteration func(iteration int)
	// onSourcesGrown, if non-nil, is called with the full source list whenever
	// retrieval appended new chunks, so streaming callers can re-emit them.
	onSourcesGrown func(sources []Source)
	// pass overrides the LLM critique call in tests; nil uses critiquePass.
	pass func(ctx context.Context, originalQuery, contextStr, answerJSON string, attemptedQueries []string, iteration int, model string) (*critiqueVerdict, error)
	// revise overrides the final answer call in tests; nil uses reviseAnswer.
	revise func(ctx context.Context, originalQuery, contextStr, answerJSON string, instructions []string, model string) (string, error)
}

// runCritiqueLoop performs one low-effort inspection and optional retrieval.
// It calls the final writer at most once, after the source context is complete.
//
// It returns the final answer JSON plus the (possibly grown) sources and
// neighbor map so callers can verify citations and report sources accurately.
// The loop is best-effort: a failed pass keeps the last good answer (the draft
// if the first pass fails) rather than erroring out.
func runCritiqueLoop(ctx context.Context, originalQuery, draftJSON string, sources []Source, overviewMap map[string]db.DocumentOverview, neighbors map[string]*rag.NeighborChunk, deps critiqueLoopDeps) (string, []Source, map[string]*rag.NeighborChunk) {
	tracer := tracing.Tracer()
	ctx, span := tracer.Start(ctx, "rag.self_critique_loop",
		traceAttrs("chat", "self_critique_loop"))
	defer span.End()

	pass := deps.pass
	if pass == nil {
		pass = critiquePass
	}

	existing := make(map[string]bool, len(sources))
	for _, s := range sources {
		existing[s.DocID+":"+strconv.Itoa(s.ChunkIndex)] = true
	}

	contextStr := formatSourceBlocksGrouped(sources, overviewMap, neighbors, deps.includeBiblio) + figureReviewNote(sources)
	current := draftJSON
	var attemptedQueries []string
	var revisionInstructions []string
	iterations := 0
	earlyExit := false
	needsRevision := false

	for iter := 1; iter <= maxCritiqueIterations; iter++ {
		iterations = iter
		if deps.onIteration != nil {
			deps.onIteration(iter)
		}

		verdict, err := pass(ctx, originalQuery, contextStr, current, attemptedQueries, iter, critiqueInspectionModel)
		if err != nil {
			logging.Ctx(ctx).Errorf("[self_critique] pass %d failed, keeping previous answer: %v", iter, err)
			span.SetAttributes(attribute.Bool("rag.self_critique.degraded", true))
			break
		}

		revisionInstructions = verdict.RevisionInstructions
		needsRevision = !verdict.QualitySufficient || len(verdict.MissingInformation) > 0 || len(revisionInstructions) > 0
		if !needsRevision {
			earlyExit = true
			break
		}
		if len(verdict.MissingInformation) == 0 || deps.retrieve == nil {
			break
		}

		queries := verdict.MissingInformation
		if len(queries) > maxCritiqueQueriesPerIteration {
			queries = queries[:maxCritiqueQueriesPerIteration]
		}
		attemptedQueries = append(attemptedQueries, queries...)

		newSources, rErr := deps.retrieve(ctx, queries)
		if rErr != nil {
			logging.Ctx(ctx).Errorf("[self_critique] retrieval for critique requests failed (keeping current answer): %v", rErr)
			break
		}

		added := 0
		for _, s := range newSources {
			key := s.DocID + ":" + strconv.Itoa(s.ChunkIndex)
			if existing[key] {
				continue
			}
			existing[key] = true
			sources = append(sources, s)
			added++
			if added >= maxCritiqueNewChunksPerIteration {
				break
			}
		}
		if added == 0 {
			// The final writer can still apply the inspection's corrections to
			// the existing context, but there is no reason to retrieve again.
			break
		}
		appended := sources[len(sources)-added:]

		// Enrich the appended chunks the same way the originals were enriched:
		// paper overviews (multi-doc) and neighbor context.
		if deps.includeBiblio {
			var newDocIDs []string
			for _, s := range appended {
				if _, ok := overviewMap[s.DocID]; !ok {
					newDocIDs = append(newDocIDs, s.DocID)
				}
			}
			if len(newDocIDs) > 0 {
				if ov, ovErr := db.GetDocumentOverviews(newDocIDs); ovErr != nil {
					logging.Ctx(ctx).Warnf("[self_critique] doc overview lookup failed (continuing without): %v", ovErr)
				} else {
					if overviewMap == nil {
						overviewMap = ov
					} else {
						for k, v := range ov {
							overviewMap[k] = v
						}
					}
				}
			}
		}
		if newNeighbors := fetchNeighborChunks(ctx, deps.userID, appended); len(newNeighbors) > 0 {
			if neighbors == nil {
				neighbors = newNeighbors
			} else {
				for k, v := range newNeighbors {
					neighbors[k] = v
				}
			}
		}

		contextStr = formatSourceBlocksGrouped(sources, overviewMap, neighbors, deps.includeBiblio) + figureReviewNote(sources)
		if deps.onSourcesGrown != nil {
			deps.onSourcesGrown(sources)
		}
		span.SetAttributes(attribute.Int(fmt.Sprintf("rag.self_critique.iter%d.added_sources", iter), added))
	}

	if needsRevision {
		revise := deps.revise
		if revise == nil {
			schema := answerSchemaFor(sources)
			revise = func(ctx context.Context, originalQuery, contextStr, answerJSON string, instructions []string, model string) (string, error) {
				return reviseAnswer(ctx, originalQuery, contextStr, answerJSON, instructions, model, schema)
			}
		}
		revised, err := revise(ctx, originalQuery, contextStr, current, revisionInstructions, deps.model)
		switch {
		case err != nil:
			logging.Ctx(ctx).Errorf("[self_critique] final revision failed, keeping draft: %v", err)
			span.SetAttributes(attribute.Bool("rag.self_critique.degraded", true))
		case !answerGrounds(revised, sources, neighbors) && answerGrounds(current, sources, neighbors):
			// The revision is meant to fix the draft, not to lose it: a
			// rewrite whose citations no longer verify (markers in the wrong
			// format, quotes paraphrased) would be refused as ungrounded
			// while the draft it replaced would have been shown.
			logging.Ctx(ctx).Warnf("[self_critique] revision has no verified evidence, keeping draft")
			span.SetAttributes(attribute.Bool("rag.self_critique.revision_rejected", true))
		default:
			current = revised
		}
	}

	span.SetAttributes(
		attribute.Int("rag.self_critique.iterations", iterations),
		attribute.Bool("rag.self_critique.early_exit", earlyExit),
		attribute.Int("rag.self_critique.total_sources", len(sources)),
		tracing.SensitiveAttr(ctx, "rag.self_critique.retrieval_requests", strings.Join(attemptedQueries, "\n")),
		tracing.LLMContentAttr(ctx, "gen_ai.completion", current),
	)
	return current, sources, neighbors
}

// critiquePass runs one lightweight inspection call and parses its plan.
func critiquePass(ctx context.Context, originalQuery, contextStr, answerJSON string, attemptedQueries []string, iteration int, _ string) (*critiqueVerdict, error) {
	tracer := tracing.Tracer()
	ctx, span := tracer.Start(ctx, "rag.self_critique",
		traceAttrs("chat", "self_critique"))
	defer span.End()

	messages := buildCritiqueMessages(originalQuery, contextStr, answerJSON, attemptedQueries)
	span.SetAttributes(
		tracing.LLMContentAttr(ctx, "gen_ai.prompt", formatMessages(messages)),
		attribute.String("gen_ai.request.reasoning_effort", critiqueInspectionReasoningEffort),
		attribute.Int("rag.self_critique.iteration", iteration),
	)

	raw, _, err := llm.ChatCompletionWithModel(ctx, messages, critiqueInspectionModel,
		llm.WithResponseFormat(critiqueVerdictSchema),
		llm.WithReasoningEffort(critiqueInspectionReasoningEffort),
	)
	if err != nil {
		span.SetStatus(codes.Error, err.Error())
		return nil, err
	}
	span.SetAttributes(tracing.LLMContentAttr(ctx, "gen_ai.completion", raw))

	var verdict critiqueVerdict
	if err := json.Unmarshal([]byte(cleanJSON(raw)), &verdict); err != nil {
		span.SetStatus(codes.Error, "failed to parse critique verdict")
		return nil, fmt.Errorf("parse critique verdict: %w", err)
	}
	span.SetAttributes(
		attribute.Bool("rag.self_critique.quality_sufficient", verdict.QualitySufficient),
		tracing.SensitiveAttr(ctx, "rag.self_critique.missing_information", strings.Join(verdict.MissingInformation, "\n")),
	)
	return &verdict, nil
}

// reviseSystemPrompt restates the parts of the answer contract that the
// grounding check enforces. The revision call sees only this prompt, not the
// answer contract, and without it the model rewrites {cite:N} markers as
// "[1]", which removes every part of an otherwise sound answer.
const reviseSystemPrompt = `Return a complete replacement answer as the required JSON schema. Use only the retrieved sources. Preserve correct content, apply the required corrections, and do not add commentary.

Keep the citation format of the current answer exactly:
- Each part's "markdown" carries inline {cite:N} markers, where N is the 0-based index into that same part's "references" array. Never write citations as [1], [Source 3] or (Author, Year) instead.
- Each reference is {"source_index": <the 1-based [Source N] number>, "quote": <1-2 sentences copied character-for-character from that source's [primary] block>}. The paper headers and the [context before]/[context after] blocks may not be quoted.
- Every part, and every section under a heading, needs at least one {cite:N} marker backed by a reference; uncited parts are removed before the answer is shown.
- "not_stated" reports what the question asks for that the sources do not state: scope "none", "part" or "all", and "what" as a short phrase in the question's own words. Update it to match your answer.`

// answerGrounds reports whether answerJSON would survive citation
// verification and the grounding check against these sources. It works on a
// copy, so the caller's verification of the final answer is unaffected.
func answerGrounds(answerJSON string, sources []Source, neighbors map[string]*rag.NeighborChunk) bool {
	var answer CitedAnswer
	if err := json.Unmarshal([]byte(answerJSON), &answer); err != nil {
		return false
	}
	verifyCitationsCount(&answer, sources, neighbors)
	ok, _ := groundAnswerCounts(&answer)
	return ok
}

// reviseAnswer is the only full-answer call made after inspection. It sees the
// possibly expanded source context and the concise list of material fixes.
func reviseAnswer(ctx context.Context, originalQuery, contextStr, answerJSON string, instructions []string, model string, schema json.RawMessage) (string, error) {
	tracer := tracing.Tracer()
	ctx, span := tracer.Start(ctx, "rag.answer_revision", traceAttrs("chat", "answer_revision"))
	defer span.End()

	var b strings.Builder
	fmt.Fprintf(&b, "## Retrieved Sources\n\n%s\n\n## Question\n\n%s\n\n## Current Answer (JSON)\n\n%s", contextStr, originalQuery, answerJSON)
	if len(instructions) > 0 {
		b.WriteString("\n\n## Required corrections\n")
		for _, instruction := range instructions {
			fmt.Fprintf(&b, "- %s\n", instruction)
		}
	}
	messages := []llm.Message{
		{Role: "system", Content: reviseSystemPrompt},
		{Role: "user", Content: b.String()},
	}
	span.SetAttributes(
		tracing.LLMContentAttr(ctx, "gen_ai.prompt", formatMessages(messages)),
		attribute.String("gen_ai.request.reasoning_effort", answerEffort(ctx)),
	)
	revised, _, err := llm.ChatCompletionWithModel(ctx, messages, model,
		llm.WithResponseFormat(schema),
		llm.WithReasoningEffort(answerEffort(ctx)),
	)
	if err != nil {
		span.SetStatus(codes.Error, err.Error())
		return "", err
	}
	span.SetAttributes(tracing.LLMContentAttr(ctx, "gen_ai.completion", revised))
	return revised, nil
}

// generateDraftAnswer runs the non-streaming draft pass used by the streaming
// self-critique flow. The draft is never shown to the user directly — it is
// fed to the critique loop, and kept as a fallback if that loop fails.
func generateDraftAnswer(ctx context.Context, messages []llm.Message, model string, sources []Source) (string, error) {
	tracer := tracing.Tracer()
	ctx, span := tracer.Start(ctx, "rag.answer_draft",
		traceAttrs("chat", "answer_draft"))
	defer span.End()

	span.SetAttributes(tracing.LLMContentAttr(ctx, "gen_ai.prompt", formatMessages(messages)))
	draft, _, err := llm.ChatCompletionWithModel(ctx, messages, model,
		llm.WithResponseFormat(answerSchemaFor(sources)),
		llm.WithReasoningEffort(answerEffort(ctx)),
	)
	if err != nil {
		span.SetStatus(codes.Error, err.Error())
		return "", err
	}
	span.SetAttributes(tracing.LLMContentAttr(ctx, "gen_ai.completion", draft))
	return draft, nil
}

// emitParsedAnswer replays an already-complete CitedAnswer through the SSE
// events the frontend expects from a live stream (tldr, markdown_delta,
// part_end). The critique loop's final answer is delivered this way (the loop
// cannot stream — the final pass is not known until it exits), as is the draft
// when the loop degrades.
func emitParsedAnswer(answer *CitedAnswer, emit func(SSEEvent)) {
	if answer == nil {
		return
	}
	data, _ := json.Marshal(map[string]string{"tldr": answer.TLDR})
	emit(SSEEvent{Event: "tldr", Data: string(data)})
	for i, part := range answer.Parts {
		md := part.Markdown
		if i > 0 {
			md = "\n\n" + md
		}
		chunk, _ := json.Marshal(map[string]string{"chunk": md})
		emit(SSEEvent{Event: "markdown_delta", Data: string(chunk)})
		emitPartEnd(emit, part)
	}
}

// emitPartEnd closes a part whose text was sent: its references, and the
// figures and tables shown below it.
func emitPartEnd(emit func(SSEEvent), part AnswerPart) {
	end := map[string]interface{}{"references": part.References}
	if len(part.Figures) > 0 {
		end["figures"] = part.Figures
	}
	data, _ := json.Marshal(end)
	emit(SSEEvent{Event: "part_end", Data: string(data)})
}
