package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"go.opentelemetry.io/otel/codes"
	oteltrace "go.opentelemetry.io/otel/trace"

	"github.com/Jumpst3r/amberglow/backend/llm"
	"github.com/Jumpst3r/amberglow/backend/rag"
)

// pendingText shows an answer while the model writes it, before its quotes
// are checked. The text goes out as provisional events the client keeps apart
// from the answer proper:
//
//   - "tldr_pending" {tldr}: the summary, once the model has written it;
//   - "part_pending" {chunk}: the next piece of the text being written;
//   - "pending_reset" {scope}: take back what was sent provisionally, the
//     part being written ("part") or everything, summary included ("answer").
//
// A verified "markdown_delta" replaces the provisional text, and a verified
// "tldr" the provisional summary. So nothing unverified stays on screen: a
// part that fails its check is taken back, and so is the whole draft when no
// part passes (before a repair or the refusal is shown).
type pendingText struct {
	emit func(SSEEvent)
	buf  strings.Builder
	// What the client holds provisionally: the summary, and text of the part
	// being written.
	tldrShown, partShown bool
}

func (p *pendingText) tldr(tldr string) {
	if strings.TrimSpace(tldr) == "" {
		return
	}
	p.tldrShown = true
	data, _ := json.Marshal(map[string]string{"tldr": tldr})
	p.emit(SSEEvent{Event: "tldr_pending", Data: string(data)})
}

func (p *pendingText) delta(s string) { p.buf.WriteString(s) }

// flush sends the text written since the last flush, as one event. It runs
// once per chunk the model streams, not per character.
func (p *pendingText) flush() {
	text := p.buf.String()
	// A character whose bytes have not all arrived waits for the next flush:
	// cut in two, each half would be sent as a replacement character.
	cut := len(text)
	for i := len(text) - 1; i >= 0 && i >= len(text)-utf8.UTFMax; i-- {
		if utf8.RuneStart(text[i]) {
			if !utf8.FullRuneInString(text[i:]) {
				cut = i
			}
			break
		}
	}
	if cut == 0 {
		return
	}
	p.partShown = true
	data, _ := json.Marshal(map[string]string{"chunk": text[:cut]})
	p.emit(SSEEvent{Event: "part_pending", Data: string(data)})
	p.buf.Reset()
	p.buf.WriteString(text[cut:])
}

// confirmed drops the provisional copy of a part about to be sent verified:
// the client replaces it on the "markdown_delta".
func (p *pendingText) confirmed() {
	p.buf.Reset()
	p.partShown = false
}

// reset takes back what was shown provisionally: "part" for the part being
// written, "answer" for all of it. It sends nothing when there is nothing to
// take back.
func (p *pendingText) reset(scope string) {
	p.buf.Reset()
	if scope == "answer" {
		if !p.tldrShown && !p.partShown {
			return
		}
		p.tldrShown = false
	} else if !p.partShown {
		return
	}
	p.partShown = false
	data, _ := json.Marshal(map[string]string{"scope": scope})
	p.emit(SSEEvent{Event: "pending_reset", Data: string(data)})
}

// partVerifier releases a streamed answer one verified part at a time.
//
// The answer model streams JSON: {"tldr": …, "parts": [{markdown, references}…]}.
// Each part is shown provisionally as it is written (pendingText), then held
// until its object closes, its quotes are checked against the sources
// (verifyCitations), and it passes the same grounding rule groundAnswerCounts
// applies to a whole answer. Only then is it emitted as the answer's own
// text, replacing the provisional copy; a part that fails is taken back. The
// verified TL;DR is held until the first part passes, so an answer with no
// verified part ends with nothing shown: the guarantee is the same as
// buffering the whole answer, but the reader watches the answer being
// written rather than waiting for its first part to be checked.
type partVerifier struct {
	sources   []Source
	neighbors map[string]*rag.NeighborChunk
	emit      func(SSEEvent)
	pending   *pendingText
	figures   *figurePlacer // made on first use

	tldr      string
	tldrSent  bool
	parts     []AnswerPart
	counts    citationCounts
	grounding groundingCounts
}

func (v *partVerifier) onTLDR(tldr string) {
	v.tldr = tldr
	v.pending.tldr(tldr)
}

func (v *partVerifier) onPart(part AnswerPart) {
	one := &CitedAnswer{Parts: []AnswerPart{part}}
	v.counts.add(verifyCitationsCount(one, v.sources, v.neighbors))
	ok, g := groundAnswerCounts(one)
	v.grounding.add(g)
	if !ok {
		v.pending.reset("part")
		return
	}
	// The verified copy below replaces what was shown of this part.
	v.pending.confirmed()
	verified := one.Parts[0]
	if v.figures == nil {
		v.figures = newFigurePlacer(v.sources)
	}
	v.figures.settle(&verified)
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
	emitPartEnd(v.emit, verified)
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
		return nil, fullJSON, notGroundedError(fullJSON)
	}
	// Ok overrides the Error the failed first attempt recorded.
	span.SetStatus(codes.Ok, "")
	emitParsedAnswer(repaired, emit)
	return repaired, repairedJSON, nil
}

func streamVerifiedAnswerOnce(ctx context.Context, messages []llm.Message, model string, sources []Source, neighbors map[string]*rag.NeighborChunk, emit func(SSEEvent), span oteltrace.Span) (*CitedAnswer, string, *partVerifier, error) {
	deltaCh, _ := llm.ChatCompletionStreamWithModel(ctx, messages, model,
		llm.WithResponseFormat(answerSchemaFor(sources)),
		llm.WithReasoningEffort(answerEffort(ctx)),
	)

	v := &partVerifier{sources: sources, neighbors: neighbors, emit: emit, pending: &pendingText{emit: emit}}
	emitter := &StructuredStreamEmitter{OnTLDR: v.onTLDR, OnPart: v.onPart, OnMarkdownDelta: v.pending.delta}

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
		v.pending.flush()
	}
	if streamErr != nil {
		v.takeBack()
		span.SetStatus(codes.Error, streamErr.Error())
		return nil, "", v, streamErr
	}

	fullJSON := emitter.FullJSON()
	parsed, err := emitter.ParsedAnswer()
	if err != nil {
		v.takeBack()
		span.SetStatus(codes.Error, "failed to parse structured answer")
		return nil, "", v, fmt.Errorf("parse structured answer: %w", err)
	}
	// A part left unclosed by a truncated stream was shown but never checked.
	v.pending.reset("part")
	setCitationCounts(span, v.counts)
	statsFrom(ctx).recordCitations(v.counts)
	recordGroundingCounts(ctx, span, v.grounding)

	// The answer of record is what the reader saw: the verified parts, in
	// order, under the model's TL;DR.
	answer := &CitedAnswer{
		TLDR: parsed.TLDR, Parts: v.parts, NotStated: parsed.NotStated,
		uncitedDropped: v.grounding.partsDropped > 0 || v.grounding.sectionsDropped > 0,
	}
	verifyNumericClaims(answer, sources, neighbors, span)
	if !hasVerifiedEvidence(answer) {
		v.takeBack()
		span.SetStatus(codes.Error, errAnswerNotGrounded.Error())
		return nil, fullJSON, v, errAnswerNotGrounded
	}
	return answer, fullJSON, v, nil
}

// takeBack withdraws what was shown provisionally when the answer fails: the
// part being written if some part was already verified (those stay), else
// the whole draft, summary included.
func (v *partVerifier) takeBack() {
	if v.tldrSent {
		v.pending.reset("part")
		return
	}
	v.pending.reset("answer")
}

func mustJSON(v interface{}) string {
	b, _ := json.Marshal(v)
	return string(b)
}
