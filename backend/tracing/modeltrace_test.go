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
	"go.opentelemetry.io/otel/trace/noop"
)

const chatResponse = `{
  "choices": [{"message": {"role": "assistant", "content": "SECRET-ANSWER about a private paper"}}],
  "usage": {"prompt_tokens": 11, "completion_tokens": 7, "total_tokens": 18}
}`

// roundTripAzureCall drives the tracing transport against a stub model-in-URL
// endpoint on ctx and returns the span it recorded.
func roundTripAzureCall(t *testing.T, ctx context.Context) tracetest.SpanStub {
	t.Helper()
	return roundTripModelCall(t, ctx, "azure_openai",
		"/openai/deployments/gpt-test/chat/completions?api-version=2024-10-21",
		`{"model":"gpt-test","messages":[{"role":"user","content":"SECRET-QUESTION"}]}`)
}

// roundTripModelCall sends body to path on a stub model API through the
// tracing transport for system, and returns the span it recorded.
func roundTripModelCall(t *testing.T, ctx context.Context, system, path, body string) tracetest.SpanStub {
	t.Helper()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, chatResponse)
	}))
	defer srv.Close()

	exporter := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
	defer tp.Shutdown(context.Background())

	transport := &modelTraceTransport{base: http.DefaultTransport, system: system, tp: tp}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, srv.URL+path, strings.NewReader(body))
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
// reach the exporter, including the completion text extracted from the
// response.
func TestModelTransportOmitsContentWhenCaptureDisabled(t *testing.T) {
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

func TestModelTransportCapturesContentWhenEnabled(t *testing.T) {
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
// traces carry the content even though the deployment-wide flag is off.
func TestModelTransportCapturesForConsentedRequest(t *testing.T) {
	t.Setenv("TRACE_LLM_CONTENT", "0")
	t.Setenv("TRACE_LLM_CONTENT_SAMPLE_EVERY", "0")

	attrs := attrsOf(roundTripAzureCall(t, WithContentConsent(context.Background(), true)))

	if v, ok := attrs["gen_ai.completion"]; !ok || !strings.Contains(v.AsString(), "SECRET-ANSWER") {
		t.Fatalf("expected a consented request to capture its completion, got %v", v.Emit())
	}
}

// The same request without consent exports metadata only, whatever the
// sampling rate is set to.
func TestModelTransportOmitsContentWithoutConsent(t *testing.T) {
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

// An OpenAI-API endpoint names the model in the body, not the URL, and is
// traced the same way as a model-in-URL one.
func TestModelTransportTracesOpenAIEndpoint(t *testing.T) {
	t.Setenv("TRACE_LLM_CONTENT", "0")
	span := roundTripModelCall(t, context.Background(), "openai", "/v1/chat/completions",
		`{"model":"gpt-body","messages":[{"role":"user","content":"hi"}]}`)
	if span.Name != "openai.chat.completion" {
		t.Errorf("span name %q, want openai.chat.completion", span.Name)
	}
	attrs := attrsOf(span)
	for key, want := range map[attribute.Key]string{
		"gen_ai.system":         "openai",
		"gen_ai.operation.name": "chat",
		"gen_ai.request.model":  "gpt-body",
	} {
		if got := attrs[key].AsString(); got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}
	if v := attrs["gen_ai.usage.total_tokens"]; v.AsInt64() != 18 {
		t.Errorf("total tokens = %v, want 18", v.Emit())
	}
}

// Without a model in the body, the model comes from the URL.
func TestModelTransportTakesModelFromURL(t *testing.T) {
	t.Setenv("TRACE_LLM_CONTENT", "0")
	span := roundTripModelCall(t, context.Background(), "azure_openai",
		"/openai/deployments/embed-test/embeddings?api-version=2024-10-21", `{"input":["x"]}`)
	if span.Name != "azure_openai.embedding" {
		t.Errorf("span name %q, want azure_openai.embedding", span.Name)
	}
	if got := attrsOf(span)["gen_ai.request.model"].AsString(); got != "embed-test" {
		t.Errorf("model %q, want embed-test", got)
	}
}

func TestModelSpanNames(t *testing.T) {
	for path, want := range map[string]string{
		"/v1/chat/completions": "chat.completion",
		"/v1/embeddings":       "embedding",
		"/v1/completions":      "completion",
		"/v1/models":           "request",
	} {
		if got := modelSpanSuffix(modelOperationName(path)); got != want {
			t.Errorf("%s: got %q, want %q", path, got, want)
		}
	}
}

type bodyMarker struct{ io.Reader }

func (bodyMarker) Close() error { return nil }

// With tracing off, the response reaches the caller untouched: its body is
// neither read nor replaced.
func TestModelTransportPassesThroughWhenNotRecording(t *testing.T) {
	want := bodyMarker{strings.NewReader(chatResponse)}
	base := roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: want, Header: http.Header{}}, nil
	})
	transport := &modelTraceTransport{base: base, system: "openai", tp: noop.NewTracerProvider()}
	req, _ := http.NewRequest(http.MethodPost, "http://model.test/v1/chat/completions", strings.NewReader(`{"model":"m"}`))
	resp, err := transport.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.Body != want {
		t.Fatal("response body was replaced although tracing is off")
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// An image sent with a prompt is not copied into the trace.
func TestExtractPromptLeavesImagesOut(t *testing.T) {
	got := extractPrompt([]byte(`{"messages":[{"role":"system","content":"rules"},{"role":"user","content":[{"type":"text","text":"What is it?"},{"type":"image_url","image_url":{"url":"data:image/png;base64,AAAA"}}]}]}`))
	if want := "[system] rules\n[user] What is it?\n[image]"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
