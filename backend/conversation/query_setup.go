package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	oteltrace "go.opentelemetry.io/otel/trace"

	"github.com/Jumpst3r/amberglow/backend/llm"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/tracing"
)

// querySetup is what retrieval needs from the question: the natural-language
// question to rerank against and the search variants to retrieve with.
type querySetup struct {
	// searchQuery is the question retrieval works from: the standalone form of
	// a follow-up, or the question as asked.
	searchQuery string
	// standalone is set only when a follow-up was resolved into a standalone
	// question; the answer prompt quotes it (answerHistory.Standalone).
	standalone string
	// queries are the search variants; never empty, queries[0] is the primary.
	queries []string
}

// prepareQueries turns the reader's question into the search variants
// retrieval runs. A follow-up used to take two light-model calls in sequence
// (contextualize, then rewrite), and retrieval waited on both; one call now
// resolves the follow-up and writes its variants together. Every failure
// falls back to searching with what is known, never to an error.
func prepareQueries(ctx context.Context, id, query, previousQuery, previousTLDR, docCtx string) querySetup {
	if previousQuery != "" && previousTLDR != "" {
		standalone, queries, err := contextualizeAndRewrite(ctx, query, previousQuery, previousTLDR, docCtx)
		if err == nil {
			oteltrace.SpanFromContext(ctx).SetAttributes(tracing.SensitiveAttr(ctx, "rag.contextualized_query", standalone))
			return querySetup{searchQuery: standalone, standalone: standalone, queries: queries}
		}
		logging.Ctx(ctx).Warnf("[conversation %s] contextualize+rewrite failed, rewriting the follow-up as asked: %v", id, err)
	}
	queries, err := rewriteQuery(ctx, query, docCtx)
	if err != nil {
		logging.Ctx(ctx).Warnf("[conversation %s] rewrite failed, using original: %v", id, err)
		queries = []string{query}
	}
	return querySetup{searchQuery: query, queries: queries}
}

var contextualizeRewriteSchema = json.RawMessage(`{
  "type": "json_schema",
  "json_schema": {
    "name": "follow_up_queries",
    "strict": true,
    "schema": {
      "type": "object",
      "properties": {
        "standalone_question": {"type": "string"},
        "search_queries": {"type": "array", "items": {"type": "string"}}
      },
      "required": ["standalone_question", "search_queries"],
      "additionalProperties": false
    }
  }
}`)

// contextualizeAndRewriteInstructions replaces the rewrite prompt's
// numbered-list output format for a follow-up, which needs two results.
const contextualizeAndRewriteInstructions = `

## This request is a follow-up

The user message is a follow-up question in a conversation, given with the previous question and a summary of the previous answer. First rewrite the follow-up into a standalone natural-language question that captures its full intent (resolve pronouns and references like "they", "that method", "the second one" from the previous turn). Then produce the search queries for that standalone question, following the principles above.

Ignore the numbered-list output format above. Return JSON with "standalone_question" (the rewritten question, phrased as a question) and "search_queries" (exactly %d flat keyword/phrase strings).`

// contextualizeAndRewrite resolves a follow-up into a standalone question and
// writes its search variants in a single light-model call.
func contextualizeAndRewrite(ctx context.Context, followUp, previousQuery, previousTLDR, docCtx string) (string, []string, error) {
	ctx, span := tracing.Tracer().Start(ctx, "prompt.contextualize_rewrite",
		traceAttrs("chat", "contextualize_rewrite"))
	defer span.End()
	// Same bound as a plain rewrite: retrieval waits on this call.
	ctx, cancel := context.WithTimeout(ctx, rewriteDeadline)
	defer cancel()

	user := fmt.Sprintf("Previous question: %s\nPrevious answer summary: %s\nFollow-up: %s", previousQuery, previousTLDR, followUp)
	if docCtx != "" {
		user = "Document context:\n" + docCtx + "\n\n" + user
	}
	messages := []llm.Message{
		{Role: "system", Content: rewriteQueryPrompt + fmt.Sprintf(contextualizeAndRewriteInstructions, numQueryVariants)},
		{Role: "user", Content: user},
	}
	span.SetAttributes(tracing.LLMContentAttr(ctx, "gen_ai.prompt", formatMessages(messages)))

	raw, _, err := llm.ChatCompletionWithModel(ctx, messages, rewriteQueryModel,
		llm.WithResponseFormat(contextualizeRewriteSchema),
		llm.WithReasoningEffort(querySetupReasoningEffort))
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			span.SetAttributes(attribute.Bool("rag.rewrite.timed_out", true))
		}
		span.SetStatus(codes.Error, err.Error())
		return "", nil, err
	}
	span.SetAttributes(tracing.LLMContentAttr(ctx, "gen_ai.completion", raw))

	standalone, queries, err := parseContextualizeRewrite(raw)
	if err != nil {
		span.SetStatus(codes.Error, err.Error())
		return "", nil, err
	}
	for i, q := range queries {
		span.SetAttributes(attribute.String(fmt.Sprintf("rag.query_variant[%d]", i+1), q))
	}
	return standalone, queries, nil
}

// parseContextualizeRewrite validates the combined call's JSON. A missing
// standalone question is an error (the caller then rewrites the follow-up as
// asked); missing variants fall back to searching the standalone question.
func parseContextualizeRewrite(raw string) (string, []string, error) {
	var out struct {
		Standalone string   `json:"standalone_question"`
		Queries    []string `json:"search_queries"`
	}
	if err := json.Unmarshal([]byte(cleanJSON(raw)), &out); err != nil {
		return "", nil, fmt.Errorf("parse follow-up queries: %w", err)
	}
	standalone := strings.TrimSpace(out.Standalone)
	if standalone == "" {
		return "", nil, errors.New("empty standalone question")
	}
	var queries []string
	for _, q := range out.Queries {
		if q = strings.TrimSpace(q); q != "" {
			queries = append(queries, q)
		}
		if len(queries) == numQueryVariants {
			break
		}
	}
	if len(queries) == 0 {
		queries = []string{standalone}
	}
	return standalone, queries, nil
}
