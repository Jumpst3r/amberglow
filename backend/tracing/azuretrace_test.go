package tracing

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"go.opentelemetry.io/otel/attribute"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

const azureChatResponse = `{
  "choices": [{"message": {"role": "assistant", "content": "SECRET-ANSWER about a private paper"}}],
  "usage": {"prompt_tokens": 11, "completion_tokens": 7, "total_tokens": 18}
}`

// roundTripAzureCall drives the tracing transport against a stub Azure OpenAI
// endpoint on ctx and returns the span it recorded.
func roundTripAzureCall(t *testing.T, ctx context.Context) tracetest.SpanStub {
	t.Helper()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, azureChatResponse)
	}))
	defer srv.Close()

	exporter := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
	defer tp.Shutdown(context.Background())

	transport := &azureTraceTransport{base: http.DefaultTransport, tp: tp}
	body := `{"model":"gpt-test","messages":[{"role":"user","content":"SECRET-QUESTION"}]}`
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		srv.URL+"/openai/deployments/gpt-test/chat/completions?api-version=2024-10-21",
		strings.NewReader(body))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	resp, err := transport.RoundTrip(req)
	if err != nil {
		t.Fatalf("round trip: %v", err)
	}
	defer resp.Body.Close()
	// The transport must still hand the full body back to the caller.
	got, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(got), "SECRET-ANSWER") {
		t.Fatalf("response body was not restored for the caller: %q", got)
	}

	spans := exporter.GetSpans()
	if len(spans) != 1 {
		t.Fatalf("expected 1 span, got %d", len(spans))
	}
	return spans[0]
}

func attrsOf(span tracetest.SpanStub) map[attribute.Key]attribute.Value {
	m := make(map[attribute.Key]attribute.Value, len(span.Attributes))
	for _, a := range span.Attributes {
		m[a.Key] = a.Value
	}
	return m
}

// With content capture off, no part of the prompt or the model's answer may
// reach the exporter — including the completion text extracted from the
// response, which used to be attached unconditionally.
func TestAzureTransportOmitsContentWhenCaptureDisabled(t *testing.T) {
	t.Setenv("TRACE_LLM_CONTENT", "0")
	t.Setenv("TRACE_LLM_CONTENT_SAMPLE_EVERY", "100")

	span := roundTripAzureCall(t, context.Background())
	attrs := attrsOf(span)

	for key, value := range attrs {
		if strings.Contains(value.Emit(), "SECRET-ANSWER") || strings.Contains(value.Emit(), "SECRET-QUESTION") {
			t.Fatalf("attribute %s exported LLM content: %q", key, value.Emit())
		}
	}
	for _, key := range []attribute.Key{"gen_ai.completion", "gen_ai.prompt", "gen_ai.response.body"} {
		if _, ok := attrs[key]; ok {
			t.Fatalf("%s must not be set when content capture is disabled", key)
		}
	}
	if marker, ok := attrs["observability.content_captured"]; !ok || marker.AsBool() {
		t.Fatal("expected an observability.content_captured=false marker")
	}

	// Metadata-only tracing still has to carry the cost/latency signal.
	if v, ok := attrs["gen_ai.usage.total_tokens"]; !ok || v.AsInt64() != 18 {
		t.Fatalf("token usage metadata should still be exported, got %v", v.Emit())
	}
	if v, ok := attrs["gen_ai.request.model"]; !ok || v.AsString() != "gpt-test" {
		t.Fatalf("model metadata should still be exported, got %v", v.Emit())
	}
}

func TestAzureTransportCapturesContentWhenEnabled(t *testing.T) {
	t.Setenv("TRACE_LLM_CONTENT", "1")
	t.Setenv("TRACE_LLM_CONTENT_SAMPLE_EVERY", "0")

	attrs := attrsOf(roundTripAzureCall(t, context.Background()))

	if v, ok := attrs["gen_ai.completion"]; !ok || !strings.Contains(v.AsString(), "SECRET-ANSWER") {
		t.Fatalf("expected the completion to be captured, got %v", v.Emit())
	}
	if v, ok := attrs["gen_ai.prompt"]; !ok || !strings.Contains(v.AsString(), "SECRET-QUESTION") {
		t.Fatalf("expected the prompt to be captured, got %v", v.Emit())
	}
	if _, ok := attrs["observability.content_captured"]; ok {
		t.Fatal("the suppression marker should be absent when content is captured")
	}
}

// The account whose question and paper these are has opted in, so its own
// traces carry the content even though the deployment-wide flag is off — the
// posture production runs in.
func TestAzureTransportCapturesForConsentedRequest(t *testing.T) {
	t.Setenv("TRACE_LLM_CONTENT", "0")
	t.Setenv("TRACE_LLM_CONTENT_SAMPLE_EVERY", "0")

	attrs := attrsOf(roundTripAzureCall(t, WithContentConsent(context.Background(), true)))

	if v, ok := attrs["gen_ai.completion"]; !ok || !strings.Contains(v.AsString(), "SECRET-ANSWER") {
		t.Fatalf("expected a consented request to capture its completion, got %v", v.Emit())
	}
}

// The same request without consent exports metadata only, whatever the
// sampling rate is set to.
func TestAzureTransportOmitsContentWithoutConsent(t *testing.T) {
	t.Setenv("TRACE_LLM_CONTENT", "0")
	t.Setenv("TRACE_LLM_CONTENT_SAMPLE_EVERY", "1")

	attrs := attrsOf(roundTripAzureCall(t, WithContentConsent(context.Background(), false)))

	for key, value := range attrs {
		if strings.Contains(value.Emit(), "SECRET-ANSWER") || strings.Contains(value.Emit(), "SECRET-QUESTION") {
			t.Fatalf("attribute %s exported content for an account that did not consent: %q", key, value.Emit())
		}
	}
	if v, ok := attrs["gen_ai.usage.total_tokens"]; !ok || v.AsInt64() != 18 {
		t.Fatalf("token usage metadata should still be exported, got %v", v.Emit())
	}
}
