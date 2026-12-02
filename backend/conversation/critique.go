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

// selfCritiquePrompt drives the critique passes of self-critique mode. The
// model receives the retrieved sources, the user question, and the current
// answer (JSON), reviews the answer against the sources with extended
// reasoning, and emits a verdict: whether quality is already sufficient, what
// information is still missing (as retrieval queries the pipeline executes),
// and a fully revised answer in the same structured schema so all downstream
// parsing, citation verification, and rendering are unchanged.
const legacySelfCritiquePrompt = `You are a meticulous scientific reviewer inside an iterative retrieval loop. You receive retrieved sources, a user question, and the CURRENT answer (JSON with "tldr" and "parts"). Your job is to critique the answer against the sources, decide whether more source material is needed, and output a verdict with a REVISED answer.

## Review checklist

Work through each point before writing the revision:

1. **Grounding.** Every factual claim must be supported by a cited source's [primary] block. Remove or explicitly soften claims the sources do not support. Never add outside knowledge.
2. **Quote fidelity.** Every reference "quote" must appear character-for-character in the cited source's [primary] block. Fix quotes that were paraphrased or drifted; drop references whose quote cannot be recovered from the [primary] text, and adjust the prose accordingly.
3. **Quantitative fidelity.** Every number, unit, and sign must match the source exactly — no rounding, unit conversion, or invented figures. Delete numbers that appear in no cited [primary] block.
4. **Coverage.** If the sources contain material that answers the question but the answer missed or under-used, incorporate it with proper citations.
5. **Attribution.** Claims tied to a specific paper should name it in "Authors (Year)" style where the context provides that header. Never invent an author or year.
6. **Citation placement.** Each {cite:N} marker must sit immediately after the specific sentence, clause, or bullet item it supports. Break up end-of-paragraph citation clusters that mix different facts: move each marker next to the fact its quote backs. Adjacent markers are only acceptable when all of them support that same single claim. How densely the answer cites is the author's call — add a marker where a substantive claim stands unsupported and the sources can back it, but do not sprinkle markers onto connective prose or synthesis, and do not strip one a real claim needs.
7. **Clarity.** Tighten wording and fix logical gaps. Preserve the mechanics the pipeline depends on: inline {cite:N} markers 0-based within each part's references. Backticks belong on literal code only: rewrite backticked math (symbols, variables, dimensions, expressions) as LaTeX and backticked names of methods, models, systems, or datasets as plain text.
8. **Shape.** The answer's shape is the author's choice — how many parts it splits into, how long they run, and whether it uses prose, headings, lists, tables, math, or a diagram. There is no target length, part count, or citation count to hit. Change the shape only where the current one actively hurts the reader (a wall of text that should be a list, a list of prose paragraphs that should be prose, a comparison that belongs in a table), never to make the answer match a template.

## Requesting more sources

After the checklist, judge whether the sources themselves are the bottleneck: the answer is vague, hedged, or incomplete because material the question needs was never retrieved.

- If so, set "quality_sufficient" to false and list 1-3 targeted search queries in "missing_information". Each query is a short keyword-style retrieval query (not a question to the user) aimed at the specific gap — e.g. "BERT ablation study attention heads" rather than "more details please". The pipeline runs these against the corpus and shows you the results next round.
- Do not repeat searches listed under "Previously requested searches" — they were already executed; if the material did not appear, it is not in the corpus.
- If the sources are adequate and the (revised) answer fully addresses the question, set "quality_sufficient" to true and leave "missing_information" empty. Do not request retrieval for marginal nice-to-haves.

## Output

Return ONLY a JSON object:
{"quality_sufficient": <bool>, "missing_information": ["<retrieval query>", ...], "revised_answer": {"tldr": "...", "parts": [{"markdown": "...", "references": [{"source_index": <1-based [Source N]>, "quote": "<verbatim [primary] extract>"}]}]}}

- "revised_answer" must always be your best complete, standalone answer given the current sources — a full replacement, not a diff or commentary — even when you also request more information.
- Do not include the critique itself, review notes, or any meta-commentary in the output.
- If the answer is already accurate and complete, return it with only minor polish; do not degrade a good answer.
- If the sources cannot support an answer at all and searching is exhausted, follow the abstention convention: a tldr stating this plainly and a single part (empty references) explaining what is missing.`

// selfCritiquePrompt deliberately produces a compact plan, never a replacement
// answer. The old prompt made the critic write an answer before retrieval and
// then write it again after retrieval.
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

	contextStr := formatSourceBlocksGrouped(sources, overviewMap, neighbors, deps.includeBiblio)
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

		contextStr = formatSourceBlocksGrouped(sources, overviewMap, neighbors, deps.includeBiblio)
		if deps.onSourcesGrown != nil {
			deps.onSourcesGrown(sources)
		}
		span.SetAttributes(attribute.Int(fmt.Sprintf("rag.self_critique.iter%d.added_sources", iter), added))
	}

	if needsRevision {
		revise := deps.revise
		if revise == nil {
			revise = reviseAnswer
		}
		revised, err := revise(ctx, originalQuery, contextStr, current, revisionInstructions, deps.model)
		if err != nil {
			logging.Ctx(ctx).Errorf("[self_critique] final revision failed, keeping draft: %v", err)
			span.SetAttributes(attribute.Bool("rag.self_critique.degraded", true))
		} else {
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

// reviseAnswer is the only full-answer call made after inspection. It sees the
// possibly expanded source context and the concise list of material fixes.
func reviseAnswer(ctx context.Context, originalQuery, contextStr, answerJSON string, instructions []string, model string) (string, error) {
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
		{Role: "system", Content: "Return a complete replacement answer as the required JSON schema. Use only the retrieved sources. Preserve correct content, apply the required corrections, and ensure every citation quote is verbatim from its cited source. Do not add commentary."},
		{Role: "user", Content: b.String()},
	}
	span.SetAttributes(
		tracing.LLMContentAttr(ctx, "gen_ai.prompt", formatMessages(messages)),
		attribute.String("gen_ai.request.reasoning_effort", answerReasoningEffort),
	)
	revised, _, err := llm.ChatCompletionWithModel(ctx, messages, model,
		llm.WithResponseFormat(citedAnswerSchema),
		llm.WithReasoningEffort(answerReasoningEffort),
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
func generateDraftAnswer(ctx context.Context, messages []llm.Message, model string) (string, error) {
	tracer := tracing.Tracer()
	ctx, span := tracer.Start(ctx, "rag.answer_draft",
		traceAttrs("chat", "answer_draft"))
	defer span.End()

	span.SetAttributes(tracing.LLMContentAttr(ctx, "gen_ai.prompt", formatMessages(messages)))
	draft, _, err := llm.ChatCompletionWithModel(ctx, messages, model,
		llm.WithResponseFormat(citedAnswerSchema),
		llm.WithReasoningEffort(answerReasoningEffort),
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
		refs, _ := json.Marshal(map[string]interface{}{"references": part.References})
		emit(SSEEvent{Event: "part_end", Data: string(refs)})
	}
}
