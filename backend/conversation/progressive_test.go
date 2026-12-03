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

func TestPartVerifier_EmitsOnlyVerifiedParts(t *testing.T) {
	sources := []Source{{DocID: "d1", Text: "Self-attention scales quadratically with the sequence length of the input."}}
	var events []SSEEvent
	v := &partVerifier{sources: sources, emit: func(ev SSEEvent) { events = append(events, ev) }}
	e := &StructuredStreamEmitter{OnTLDR: v.onTLDR, OnPart: v.onPart}

	feedInPieces(e, `{"tldr":"Quadratic.","parts":[`+
		// Fabricated quote: must never be shown, and must not release the TL;DR.
		`{"markdown":"Made up {cite:0}.","references":[{"source_index":1,"quote":"attention is linear in practice"}]},`+
		`{"markdown":"It is quadratic {cite:0}.","references":[{"source_index":1,"quote":"scales quadratically with the sequence length"}]},`+
		`{"markdown":"Still quadratic {cite:0}.","references":[{"source_index":1,"quote":"Self-attention scales quadratically"}]}`+
		`]}`, 5)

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
	var events []SSEEvent
	v := &partVerifier{sources: sources, emit: func(ev SSEEvent) { events = append(events, ev) }}
	e := &StructuredStreamEmitter{OnTLDR: v.onTLDR, OnPart: v.onPart}
	feedInPieces(e, `{"tldr":"x","parts":[{"markdown":"Claim {cite:0}.","references":[{"source_index":1,"quote":"transformers are fast"}]}]}`, 7)
	if len(events) != 0 {
		t.Fatalf("emitted %d events for an ungrounded answer", len(events))
	}
}
