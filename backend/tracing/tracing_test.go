package tracing

import (
	"context"
	"testing"

	"go.opentelemetry.io/otel/trace"
)

func TestCaptureLLMContentIsOptIn(t *testing.T) {
	t.Setenv("TRACE_LLM_CONTENT", "0")
	t.Setenv("TRACE_LLM_CONTENT_SAMPLE_EVERY", "0")
	if CaptureLLMContent(context.Background()) {
		t.Fatal("LLM content should be disabled by default")
	}

	t.Setenv("TRACE_LLM_CONTENT", "1")
	if !CaptureLLMContent(context.Background()) {
		t.Fatal("explicit LLM content capture should be enabled")
	}
}

// Sampling is a way to reduce how much content an opted-in deployment exports.
// It must never export content on its own, which is what production relies on
// when it runs with TRACE_LLM_CONTENT=0 and a sampling rate configured.
func TestCaptureLLMContentSamplingNeverEnablesCapture(t *testing.T) {
	t.Setenv("TRACE_LLM_CONTENT", "0")
	t.Setenv("TRACE_LLM_CONTENT_SAMPLE_EVERY", "100")

	for i := 0; i < 1000; i++ {
		if CaptureLLMContent(context.Background()) {
			t.Fatal("sampling must not enable content capture while TRACE_LLM_CONTENT=0")
		}
		if CaptureLLMContent(ctxWithTraceID(t, uint64(i))) {
			t.Fatalf("sampling must not enable content capture for trace %d", i)
		}
	}
}

func TestCaptureLLMContentSamplingNarrowsEnabledCapture(t *testing.T) {
	t.Setenv("TRACE_LLM_CONTENT", "1")
	t.Setenv("TRACE_LLM_CONTENT_SAMPLE_EVERY", "10")

	captured := 0
	for i := 0; i < 100; i++ {
		if CaptureLLMContent(ctxWithTraceID(t, uint64(i))) {
			captured++
		}
	}
	if captured == 0 || captured >= 100 {
		t.Fatalf("expected sampling to capture some but not all traces, got %d/100", captured)
	}

	// All LLM calls of one request share the trace ID, so they must agree.
	ctx := ctxWithTraceID(t, 10)
	first := CaptureLLMContent(ctx)
	for i := 0; i < 10; i++ {
		if CaptureLLMContent(ctx) != first {
			t.Fatal("capture decision must be stable for a given trace ID")
		}
	}
}

func TestCaptureLLMContentInvalidSampleDisablesCapture(t *testing.T) {
	t.Setenv("TRACE_LLM_CONTENT", "1")
	t.Setenv("TRACE_LLM_CONTENT_SAMPLE_EVERY", "one-hundred")
	if CaptureLLMContent(context.Background()) {
		t.Fatal("an unparseable sampling rate must not fall back to capturing everything")
	}
}

func TestLLMContentAttrMarksSuppressedContent(t *testing.T) {
	t.Setenv("TRACE_LLM_CONTENT", "0")
	t.Setenv("TRACE_LLM_CONTENT_SAMPLE_EVERY", "100")

	attr := LLMContentAttr(context.Background(), "gen_ai.completion", "secret answer")
	if string(attr.Key) == "gen_ai.completion" {
		t.Fatal("completion text must not be attached when capture is disabled")
	}
	if string(attr.Key) != "observability.content_captured" || attr.Value.AsBool() {
		t.Fatalf("expected a content_captured=false marker, got %v=%v", attr.Key, attr.Value.Emit())
	}
}

// ctxWithTraceID builds a context carrying a valid span context whose trace ID
// encodes n, so sampling decisions are deterministic per "request".
func ctxWithTraceID(t *testing.T, n uint64) context.Context {
	t.Helper()
	var tid trace.TraceID
	for i := 0; i < 8; i++ {
		tid[7-i] = byte(n >> (8 * i))
	}
	tid[15] = 1 // keep the ID non-zero so it is always valid
	sc := trace.NewSpanContext(trace.SpanContextConfig{
		TraceID: tid,
		SpanID:  trace.SpanID{1, 2, 3, 4, 5, 6, 7, 8},
	})
	return trace.ContextWithSpanContext(context.Background(), sc)
}

// Consent recorded on the context is its own route to capture: it does not
// need the deployment-wide flag, which production leaves at 0.
func TestCaptureLLMContentFollowsConsent(t *testing.T) {
	t.Setenv("TRACE_LLM_CONTENT", "0")
	t.Setenv("TRACE_LLM_CONTENT_SAMPLE_EVERY", "0")

	if CaptureLLMContent(WithContentConsent(context.Background(), true)) != true {
		t.Fatal("consent should enable capture without the deployment flag")
	}
	if CaptureLLMContent(WithContentConsent(context.Background(), false)) {
		t.Fatal("a withheld consent must not capture")
	}
	if CaptureLLMContent(context.Background()) {
		t.Fatal("a context that never recorded a decision must not capture")
	}
}

// A code path that forgets to resolve consent exports nothing, rather than
// falling back to whatever the deployment default happens to be.
func TestContentConsentDefaultsToNo(t *testing.T) {
	if ContentConsent(context.Background()) {
		t.Fatal("absent consent must read as no")
	}
	if ContentConsent(WithContentConsent(context.Background(), false)) {
		t.Fatal("false consent must read as no")
	}
	if !ContentConsent(WithContentConsent(context.Background(), true)) {
		t.Fatal("recorded consent must read as yes")
	}
}

// The operator override still applies to requests that carry no consent —
// it is the debugging path, and it is the one thing production keeps off.
func TestDeploymentFlagOverridesAbsentConsent(t *testing.T) {
	t.Setenv("TRACE_LLM_CONTENT", "1")
	t.Setenv("TRACE_LLM_CONTENT_SAMPLE_EVERY", "0")
	if !CaptureLLMContent(context.Background()) {
		t.Fatal("TRACE_LLM_CONTENT=1 should still capture for unconsented contexts")
	}
}

// Debug tracing means full traces: sampling thins the operator override, but
// an opted-in account is captured on every request.
func TestConsentedCaptureIsNotSampled(t *testing.T) {
	t.Setenv("TRACE_LLM_CONTENT", "0")
	t.Setenv("TRACE_LLM_CONTENT_SAMPLE_EVERY", "10")

	for i := 0; i < 100; i++ {
		if !CaptureLLMContent(WithContentConsent(ctxWithTraceID(t, uint64(i)), true)) {
			t.Fatalf("consented trace %d must be captured in full", i)
		}
	}
}

// The attribute helpers every call site uses inherit the consent decision, so
// no span carries content for an account that did not agree.
func TestLLMContentAttrFollowsConsent(t *testing.T) {
	t.Setenv("TRACE_LLM_CONTENT", "0")
	t.Setenv("TRACE_LLM_CONTENT_SAMPLE_EVERY", "0")

	withheld := LLMContentAttr(WithContentConsent(context.Background(), false), "gen_ai.prompt", "a private question")
	if string(withheld.Key) != "observability.content_captured" {
		t.Fatalf("expected the suppression marker, got %s", withheld.Key)
	}
	granted := SensitiveAttr(WithContentConsent(context.Background(), true), "rag.query", "a private question")
	if string(granted.Key) != "rag.query" || granted.Value.AsString() != "a private question" {
		t.Fatalf("expected the consented value to be attached, got %s=%v", granted.Key, granted.Value.Emit())
	}
}
