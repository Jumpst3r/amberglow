package conversation

import (
	"context"
	"strings"
	"testing"

	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	oteltrace "go.opentelemetry.io/otel/trace"
)

func noopSpan() oteltrace.Span { return oteltrace.SpanFromContext(context.Background()) }

// A critiqued answer whose quote verifies but whose part lost its marker is
// repaired once, from the raw JSON the model wrote.
func TestGroundCritiquedAnswerRepairsWhenAQuoteVerified(t *testing.T) {
	answer := &CitedAnswer{TLDR: "t", Parts: []AnswerPart{{
		Markdown:   "SOSD-Net learns both tasks jointly.",
		References: markerTestRefs()[:1],
	}}}
	fixed := &CitedAnswer{TLDR: "t", Parts: []AnswerPart{{Markdown: "fixed {cite:0}", References: markerTestRefs()[:1]}}}
	calls := 0
	got := groundCritiquedAnswer(context.Background(), noopSpan(), answer, `{"raw":true}`, markerTestSources(), nil,
		func(raw string, c citationCounts, g groundingCounts) *CitedAnswer {
			calls++
			if raw != `{"raw":true}` || c.kept != 1 || g.partsDropped != 1 {
				t.Errorf("repair got raw=%q counts=%+v grounding=%+v", raw, c, g)
			}
			return fixed
		})
	if calls != 1 || got != fixed {
		t.Fatalf("calls=%d got=%+v, want the repaired answer", calls, got)
	}
}

// With no verified quote there is nothing to repair from: no model call.
func TestGroundCritiquedAnswerSkipsRepairWithoutVerifiedQuote(t *testing.T) {
	answer := &CitedAnswer{Parts: []AnswerPart{{
		Markdown:   "A claim. {cite:0}",
		References: []AnswerReference{{SourceIndex: 1, Quote: "a sentence no source contains anywhere at all"}},
	}}}
	got := groundCritiquedAnswer(context.Background(), noopSpan(), answer, "{}", markerTestSources(), nil,
		func(string, citationCounts, groundingCounts) *CitedAnswer {
			t.Fatal("repair must not run without a verified quote")
			return nil
		})
	if got != nil {
		t.Fatalf("got %+v, want nil", got)
	}
}

func TestGroundCritiquedAnswerKeepsGroundedAnswer(t *testing.T) {
	answer := &CitedAnswer{Parts: []AnswerPart{{
		Markdown:   "SOSD-Net learns both tasks jointly. {cite:0}",
		References: markerTestRefs()[:1],
	}}}
	got := groundCritiquedAnswer(context.Background(), noopSpan(), answer, "{}", markerTestSources(), nil,
		func(string, citationCounts, groundingCounts) *CitedAnswer {
			t.Fatal("a grounded answer needs no repair")
			return nil
		})
	if got != answer || len(got.Parts) != 1 {
		t.Fatalf("got %+v", got)
	}
}

// A withheld answer is a failure on the root span, not a success.
func TestUngroundedAnswerMarksRootSpan(t *testing.T) {
	exporter := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
	_, span := tp.Tracer("test").Start(context.Background(), "rag.pipeline")
	resp := ungroundedAnswer(context.Background(), span, "id", "q", "trace", firstSearch{})
	span.End()
	if resp.Status != "ungrounded_answer" {
		t.Fatalf("status = %q", resp.Status)
	}
	stubs := exporter.GetSpans()
	if len(stubs) != 1 {
		t.Fatalf("spans = %d", len(stubs))
	}
	if stubs[0].Status.Code != codes.Error || stubs[0].Status.Description == "" {
		t.Errorf("status = %+v, want an Error with a message", stubs[0].Status)
	}
	found := false
	for _, a := range stubs[0].Attributes {
		if a.Key == "rag.answer.ungrounded" && a.Value.AsBool() {
			found = true
		}
	}
	if !found {
		t.Error("rag.answer.ungrounded not recorded")
	}
}

// A withheld answer after a weak first search says the library does not
// appear to cover the question, and offers research only where it can run.
func TestUngroundedAnswerThinCoverage(t *testing.T) {
	cases := []struct {
		name     string
		first    firstSearch
		thin     bool
		research bool
	}{
		{"weak first search, research on", firstSearch{best: 0.42, scored: true, offerResearch: true}, true, true},
		{"weak first search, research off", firstSearch{best: 0.42, scored: true}, true, false},
		{"strong first search", firstSearch{best: 0.85, scored: true, offerResearch: true}, false, false},
		{"unscored", firstSearch{offerResearch: true}, false, false},
	}
	plain := tldrOf(t, ungroundedResponse("id", "q", "trace"))
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			resp := ungroundedAnswer(context.Background(), noopSpan(), "id", "q", "trace", c.first)
			if resp.Status != "ungrounded_answer" {
				t.Fatalf("status = %q, want the ungrounded status clients already handle", resp.Status)
			}
			tldr := tldrOf(t, resp)
			if got := tldr != plain; got != c.thin {
				t.Fatalf("thin reply = %v, want %v (tldr %q)", got, c.thin, tldr)
			}
			if got := strings.Contains(resp.StructuredAnswer, "Researching the question"); got != c.research {
				t.Errorf("research offer = %v, want %v: %s", got, c.research, resp.StructuredAnswer)
			}
		})
	}
}
