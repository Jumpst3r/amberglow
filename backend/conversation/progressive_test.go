package conversation

import (
	"encoding/json"
	"strings"
	"testing"
)

// feedInPieces writes s to the emitter a few bytes at a time, the way a
// model stream arrives.
func feedInPieces(e *StructuredStreamEmitter, s string, n int) {
	for i := 0; i < len(s); i += n {
		end := i + n
		if end > len(s) {
			end = len(s)
		}
		e.Write(s[i:end])
	}
}

func TestStructuredStreamEmitter_OnPartSeesWholePart(t *testing.T) {
	var parts []AnswerPart
	e := &StructuredStreamEmitter{OnPart: func(p AnswerPart) { parts = append(parts, p) }}
	feedInPieces(e, `{"tldr":"short","parts":[`+
		`{"markdown":"First {cite:0}.","references":[{"source_index":1,"quote":"alpha beta"}]},`+
		`{"references":[{"source_index":2,"quote":"gamma"},{"source_index":1,"quote":"delta"}],"markdown":"Second {cite:1}."}`+
		`]}`, 3)

	if len(parts) != 2 {
		t.Fatalf("got %d parts, want 2", len(parts))
	}
	if parts[0].Markdown != "First {cite:0}." || len(parts[0].References) != 1 || parts[0].References[0].Quote != "alpha beta" {
		t.Errorf("part 0 = %+v", parts[0])
	}
	// Key order reversed: references before markdown must still pair up.
	if parts[1].Markdown != "Second {cite:1}." || len(parts[1].References) != 2 || parts[1].References[1].SourceIndex != 1 {
		t.Errorf("part 1 = %+v", parts[1])
	}
}

// newTestVerifier wires a partVerifier and its emitter as
// streamVerifiedAnswerOnce does, recording every event.
func newTestVerifier(sources []Source, events *[]SSEEvent) (*partVerifier, *StructuredStreamEmitter) {
	emit := func(ev SSEEvent) { *events = append(*events, ev) }
	v := &partVerifier{sources: sources, emit: emit, pending: &pendingText{emit: emit}}
	return v, &StructuredStreamEmitter{OnTLDR: v.onTLDR, OnPart: v.onPart, OnMarkdownDelta: v.pending.delta}
}

// feedFlushing writes s a few bytes at a time and flushes the provisional
// text after each write, as the model stream loop does.
func feedFlushing(v *partVerifier, e *StructuredStreamEmitter, s string, n int) {
	for i := 0; i < len(s); i += n {
		e.Write(s[i:min(i+n, len(s))])
		v.pending.flush()
	}
}

// verifiedOnly drops the provisional events, leaving what the answer of
// record is made of.
func verifiedOnly(events []SSEEvent) []SSEEvent {
	var out []SSEEvent
	for _, ev := range events {
		switch ev.Event {
		case "tldr_pending", "part_pending", "pending_reset":
		default:
			out = append(out, ev)
		}
	}
	return out
}

func TestPartVerifier_EmitsOnlyVerifiedParts(t *testing.T) {
	sources := []Source{{DocID: "d1", Text: "Self-attention scales quadratically with the sequence length of the input."}}
	var all []SSEEvent
	v, e := newTestVerifier(sources, &all)

	feedInPieces(e, `{"tldr":"Quadratic.","parts":[`+
		// Fabricated quote: must never be shown, and must not release the TL;DR.
		`{"markdown":"Made up {cite:0}.","references":[{"source_index":1,"quote":"attention is linear in practice"}]},`+
		`{"markdown":"It is quadratic {cite:0}.","references":[{"source_index":1,"quote":"scales quadratically with the sequence length"}]},`+
		`{"markdown":"Still quadratic {cite:0}.","references":[{"source_index":1,"quote":"Self-attention scales quadratically"}]}`+
		`]}`, 5)
	events := verifiedOnly(all)

	var kinds []string
	var md strings.Builder
	for _, ev := range events {
		kinds = append(kinds, ev.Event)
		if ev.Event == "markdown_delta" {
			var d map[string]string
			_ = json.Unmarshal([]byte(ev.Data), &d)
			md.WriteString(d["chunk"])
		}
	}
	want := "tldr,markdown_delta,part_end,markdown_delta,part_end"
	if got := strings.Join(kinds, ","); got != want {
		t.Fatalf("events = %s, want %s", got, want)
	}
	if strings.Contains(md.String(), "Made up") {
		t.Errorf("unverified part reached the client: %q", md.String())
	}
	if md.String() != "It is quadratic {cite:0}.\n\nStill quadratic {cite:0}." {
		t.Errorf("markdown = %q", md.String())
	}
	if len(v.parts) != 2 || v.counts.dropped != 1 || v.counts.kept != 2 {
		t.Errorf("parts=%d counts=%+v", len(v.parts), v.counts)
	}
}

func TestPartVerifier_NothingEmittedWhenNoPartVerifies(t *testing.T) {
	sources := []Source{{DocID: "d1", Text: "Completely unrelated passage about protein folding."}}
	var all []SSEEvent
	v, e := newTestVerifier(sources, &all)
	feedFlushing(v, e, `{"tldr":"x","parts":[{"markdown":"Claim {cite:0}.","references":[{"source_index":1,"quote":"transformers are fast"}]}]}`, 7)
	v.takeBack()
	if events := verifiedOnly(all); len(events) != 0 {
		t.Fatalf("emitted %d verified events for an ungrounded answer", len(events))
	}
	// The draft was shown as it was written, then taken back whole.
	if last := all[len(all)-1]; last.Event != "pending_reset" || !strings.Contains(last.Data, `"answer"`) {
		t.Fatalf("last event = %s %s, want the whole draft taken back", last.Event, last.Data)
	}
}

// The reader sees each part as it is written; a part that fails its check
// is taken back, and a verified part replaces its provisional copy.
func TestPartVerifier_ShowsPartsAsTheyAreWritten(t *testing.T) {
	sources := []Source{{DocID: "d1", Text: "Self-attention scales quadratically with the sequence length of the input."}}
	var all []SSEEvent
	v, e := newTestVerifier(sources, &all)
	feedFlushing(v, e, `{"tldr":"Quadratic.","parts":[`+
		`{"markdown":"Made up {cite:0}.","references":[{"source_index":1,"quote":"attention is linear in practice"}]},`+
		`{"markdown":"It is quadratic {cite:0}.","references":[{"source_index":1,"quote":"scales quadratically with the sequence length"}]}`+
		`]}`, 6)

	// Replay the events as the client does.
	var confirmed, pending strings.Builder
	var tldrPending, tldr string
	var kinds []string
	for _, ev := range all {
		var d map[string]any
		_ = json.Unmarshal([]byte(ev.Data), &d)
		if len(kinds) == 0 || kinds[len(kinds)-1] != ev.Event {
			kinds = append(kinds, ev.Event)
		}
		switch ev.Event {
		case "tldr_pending":
			tldrPending = d["tldr"].(string)
		case "tldr":
			tldr = d["tldr"].(string)
		case "part_pending":
			pending.WriteString(d["chunk"].(string))
			if strings.Contains(pending.String(), "It is quadratic") && strings.Contains(pending.String(), "Made up") {
				t.Fatalf("failed part was not taken back before the next was shown: %q", pending.String())
			}
		case "pending_reset":
			pending.Reset()
		case "markdown_delta":
			pending.Reset()
			confirmed.WriteString(d["chunk"].(string))
		}
	}
	want := "tldr_pending,part_pending,pending_reset,part_pending,tldr,markdown_delta,part_end"
	if got := strings.Join(kinds, ","); got != want {
		t.Fatalf("events = %s, want %s", got, want)
	}
	if tldrPending != "Quadratic." || tldr != "Quadratic." {
		t.Errorf("tldr pending=%q verified=%q", tldrPending, tldr)
	}
	if confirmed.String() != "It is quadratic {cite:0}." || pending.Len() != 0 {
		t.Errorf("confirmed=%q pending=%q", confirmed.String(), pending.String())
	}
	// Nothing is left to take back once the last part was verified.
	n := len(all)
	v.pending.reset("part")
	if len(all) != n {
		t.Errorf("reset after the last verified part sent %s", all[n].Event)
	}
}

// Non-ASCII text survives being streamed in pieces that cut through its
// characters and escapes, in the provisional text and in the parts.
func TestStreamKeepsCharactersCutBetweenChunks(t *testing.T) {
	want := "systems’ native defenses—for example 😀 é"
	raw := `{"tldr":"t","parts":[{"markdown":"systems’ native defenses\u2014for example \ud83d\ude00 \u00e9","references":[]}]}`
	for _, n := range []int{1, 2, 3, 5} {
		var all []SSEEvent
		v, e := newTestVerifier(nil, &all)
		var parts []AnswerPart
		e.OnPart = func(p AnswerPart) { parts = append(parts, p); v.onPart(p) }
		feedFlushing(v, e, raw, n)
		var pending strings.Builder
		for _, ev := range all {
			if ev.Event == "part_pending" {
				var d map[string]string
				_ = json.Unmarshal([]byte(ev.Data), &d)
				pending.WriteString(d["chunk"])
			}
		}
		if pending.String() != want {
			t.Errorf("pieces of %d: provisional text = %q", n, pending.String())
		}
		if len(parts) != 1 || parts[0].Markdown != want {
			t.Errorf("pieces of %d: part = %+v", n, parts)
		}
	}
}
