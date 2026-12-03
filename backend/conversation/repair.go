package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"go.opentelemetry.io/otel/attribute"
	oteltrace "go.opentelemetry.io/otel/trace"

	"github.com/Jumpst3r/amberglow/backend/llm"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/rag"
)

// groundAnswerCtx runs groundAnswerCounts and records what it removed on the span
// and the request's stats.
func groundAnswerCtx(ctx context.Context, span oteltrace.Span, answer *CitedAnswer) bool {
	ok, c := groundAnswerCounts(answer)
	recordGroundingCounts(ctx, span, c)
	return ok
}

func recordGroundingCounts(ctx context.Context, span oteltrace.Span, c groundingCounts) {
	statsFrom(ctx).recordGrounding(c)
	if span != nil && (c.partsDropped > 0 || c.sectionsDropped > 0) {
		span.SetAttributes(
			attribute.Int("rag.grounding.parts_dropped", c.partsDropped),
			attribute.Int("rag.grounding.sections_dropped", c.sectionsDropped),
		)
	}
}

// shouldRepairGrounding decides whether an answer that lost every part during
// grounding is worth one more model call. It is only when at least one quote
// verified: the sources then demonstrably support part of the answer and what
// failed is the citation plumbing (markers, sections), which a targeted
// instruction fixes. An answer with no verified quote at all is not retried —
// asking again would only pressure the model to produce quotes it does not
// have.
func shouldRepairGrounding(c citationCounts) bool {
	return c.kept > 0
}

// groundingRepairPrompt tells the model why its answer was withheld. It is
// server-authored; the only variable content is counts.
func groundingRepairPrompt(c citationCounts, g groundingCounts) string {
	var b strings.Builder
	b.WriteString("Your previous answer could not be shown: after citation verification, no part of it kept a valid citation marker, so every part was removed.\n\n")
	fmt.Fprintf(&b, "Verification found %d quote(s) that match the sources verbatim, so the sources do support an answer. ", c.kept)
	if c.dropped > 0 {
		fmt.Fprintf(&b, "%d quote(s) did not appear in the [primary] block of the source they named and were removed. ", c.dropped)
	}
	if c.markersInvalid > 0 {
		fmt.Fprintf(&b, "%d {cite:N} marker(s) pointed at no entry of their part's references array and were removed. ", c.markersInvalid)
	}
	if g.sectionsDropped > 0 {
		fmt.Fprintf(&b, "%d section(s) carried no valid marker and were removed. ", g.sectionsDropped)
	}
	b.WriteString(`

Rewrite the answer in the same JSON format, fixing the citations:
- {cite:N} is 0-based into *that part's own* "references" array — {cite:0} is the part's first reference — never a [Source N] number.
- Every section (the text before a part's first heading, and each heading with the text under it) needs at least one {cite:N} marker.
- Every "quote" must be copied character for character from the [primary] block of the source named by its "source_index".
Keep only claims the sources support; drop any you cannot cite.`)
	return b.String()
}

// repairGrounding asks the model once to fix the citations of an answer that
// grounding emptied, given the raw JSON it produced. It returns the verified,
// grounded answer, or nil when the repair also fails or cannot be attempted.
// The outcome is recorded on the span and the request's stats.
func repairGrounding(ctx context.Context, span oteltrace.Span, messages []llm.Message, model, rawJSON string, counts citationCounts, grounding groundingCounts, sources []Source, neighbors map[string]*rag.NeighborChunk) (*CitedAnswer, string) {
	if len(messages) == 0 || strings.TrimSpace(rawJSON) == "" || !shouldRepairGrounding(counts) {
		return nil, ""
	}
	repaired := repairMessages(messages, rawJSON, counts, grounding)
	text, _, err := llm.ChatCompletionWithModel(ctx, repaired, model,
		llm.WithResponseFormat(citedAnswerSchema),
		llm.WithReasoningEffort(answerReasoningEffort),
	)
	answer, ok := (*CitedAnswer)(nil), false
	if err != nil {
		logging.Ctx(ctx).Warnf("[grounding_repair] model call failed: %v", err)
	} else {
		var parsed CitedAnswer
		if perr := json.Unmarshal([]byte(text), &parsed); perr != nil {
			logging.Ctx(ctx).Warnf("[grounding_repair] unparsable answer: %v", perr)
		} else {
			statsFrom(ctx).recordCitations(verifyCitations(&parsed, sources, neighbors, span))
			verifyNumericClaims(&parsed, sources, neighbors, span)
			if groundAnswerCtx(ctx, span, &parsed) {
				answer, ok = &parsed, true
			}
		}
	}
	statsFrom(ctx).recordRepair(ok)
	if span != nil {
		span.SetAttributes(attribute.Bool("rag.grounding_repair.ok", ok))
	}
	if !ok {
		return nil, ""
	}
	return answer, text
}

func repairMessages(messages []llm.Message, rawJSON string, c citationCounts, g groundingCounts) []llm.Message {
	out := make([]llm.Message, 0, len(messages)+2)
	out = append(out, messages...)
	out = append(out,
		llm.Message{Role: "assistant", Content: rawJSON},
		llm.Message{Role: "user", Content: groundingRepairPrompt(c, g)},
	)
	return out
}
