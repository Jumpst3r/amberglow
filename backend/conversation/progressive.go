package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"go.opentelemetry.io/otel/codes"
	oteltrace "go.opentelemetry.io/otel/trace"

	"github.com/Jumpst3r/amberglow/backend/llm"
	"github.com/Jumpst3r/amberglow/backend/rag"
)

// partVerifier releases a streamed answer one verified part at a time.
//
// The answer model streams JSON: {"tldr": …, "parts": [{markdown, references}…]}.
// Nothing is sent to the client when it arrives. Each part is held until its
// object closes, its quotes are checked against the sources (verifyCitations),
// and it passes the same grounding rule groundAnswerCounts applies to a whole
// answer.
// Only then is it emitted. The TL;DR is held until the first part passes, so
// an answer with no verified part shows nothing at all: the guarantee is the
// same as buffering the whole answer, but the reader sees the first paragraph
// as soon as it is written rather than when the last one is.
type partVerifier struct {
	sources   []Source
	neighbors map[string]*rag.NeighborChunk
	emit      func(SSEEvent)

	tldr      string
	tldrSent  bool
	parts     []AnswerPart
	counts    citationCounts
	grounding groundingCounts
}

func (v *partVerifier) onTLDR(tldr string) { v.tldr = tldr }

func (v *partVerifier) onPart(part AnswerPart) {
	one := &CitedAnswer{Parts: []AnswerPart{part}}
	v.counts.add(verifyCitationsCount(one, v.sources, v.neighbors))
	ok, g := groundAnswerCounts(one)
	v.grounding.add(g)
	if !ok {
		return
	}
	verified := one.Parts[0]
	if !v.tldrSent {
		v.tldrSent = true
		data, _ := json.Marshal(map[string]string{"tldr": v.tldr})
		v.emit(SSEEvent{Event: "tldr", Data: string(data)})
	}
	md := verified.Markdown
	if len(v.parts) > 0 {
		md = "\n\n" + md
	}
	chunk, _ := json.Marshal(map[string]string{"chunk": md})
	v.emit(SSEEvent{Event: "markdown_delta", Data: string(chunk)})
	refs, _ := json.Marshal(map[string]interface{}{"references": verified.References})
	v.emit(SSEEvent{Event: "part_end", Data: string(refs)})
	v.parts = append(v.parts, verified)
}

// streamVerifiedAnswer runs the streamed answer call and emits each part once
// it is verified (see partVerifier). It returns the answer made of exactly the
// parts that were shown, or errAnswerNotGrounded when none survived — in which
// case nothing has been emitted and the caller returns the ungrounded response.
//
// When no part survived but some quotes did verify, the model is asked once to
// fix its citations (repairGrounding). Nothing was emitted for the first
// attempt, so a successful repair is replayed as if it were the only answer.
func streamVerifiedAnswer(ctx context.Context, messages []llm.Message, model string, sources []Source, neighbors map[string]*rag.NeighborChunk, emit func(SSEEvent), span oteltrace.Span) (*CitedAnswer, string, error) {
	answer, fullJSON, v, err := streamVerifiedAnswerOnce(ctx, messages, model, sources, neighbors, emit, span)
	if !errors.Is(err, errAnswerNotGrounded) || v == nil || len(v.parts) > 0 {
		return answer, fullJSON, err
	}
	repaired, repairedJSON := repairGrounding(ctx, span, messages, model, fullJSON, v.counts, v.grounding, sources, neighbors)
	if repaired == nil {
		return nil, fullJSON, errAnswerNotGrounded
	}
	// Ok overrides the Error the failed first attempt recorded.
	span.SetStatus(codes.Ok, "")
	emitParsedAnswer(repaired, emit)
	return repaired, repairedJSON, nil
}

func streamVerifiedAnswerOnce(ctx context.Context, messages []llm.Message, model string, sources []Source, neighbors map[string]*rag.NeighborChunk, emit func(SSEEvent), span oteltrace.Span) (*CitedAnswer, string, *partVerifier, error) {
	deltaCh, _ := llm.ChatCompletionStreamWithModel(ctx, messages, model,
		llm.WithResponseFormat(citedAnswerSchema),
		llm.WithReasoningEffort(answerReasoningEffort),
	)

	v := &partVerifier{sources: sources, neighbors: neighbors, emit: emit}
	emitter := &StructuredStreamEmitter{OnTLDR: v.onTLDR, OnPart: v.onPart}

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
	}
	if streamErr != nil {
		span.SetStatus(codes.Error, streamErr.Error())
		return nil, "", v, streamErr
	}

	fullJSON := emitter.FullJSON()
	parsed, err := emitter.ParsedAnswer()
	if err != nil {
		span.SetStatus(codes.Error, "failed to parse structured answer")
		return nil, "", v, fmt.Errorf("parse structured answer: %w", err)
	}
	setCitationCounts(span, v.counts)
	statsFrom(ctx).recordCitations(v.counts)
	recordGroundingCounts(ctx, span, v.grounding)

	// The answer of record is what the reader saw: the verified parts, in
	// order, under the model's TL;DR.
	answer := &CitedAnswer{TLDR: parsed.TLDR, Parts: v.parts}
	verifyNumericClaims(answer, sources, neighbors, span)
	if !hasVerifiedEvidence(answer) {
		span.SetStatus(codes.Error, errAnswerNotGrounded.Error())
		return nil, fullJSON, v, errAnswerNotGrounded
	}
	return answer, fullJSON, v, nil
}

func mustJSON(v interface{}) string {
	b, _ := json.Marshal(v)
	return string(b)
}
