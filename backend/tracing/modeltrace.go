package tracing

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

// modelTraceTransport is an http.RoundTripper that creates OTel spans for
// calls to an OpenAI-style model API (chat completions, completions,
// embeddings), capturing token usage, model, and cost-relevant metadata.
// Prompts, completions and raw response bodies are exported only when content
// capture is explicitly opted into (see CaptureLLMContent).
type modelTraceTransport struct {
	base http.RoundTripper
	// system is the gen_ai.system attribute and the span name prefix
	// ("openai", "azure_openai").
	system string
	// tp overrides the process-wide LangSmith provider; only tests set it.
	tp trace.TracerProvider
}

// provider returns the tracer provider spans are created from.
func (t *modelTraceTransport) provider() trace.TracerProvider {
	if t.tp != nil {
		return t.tp
	}
	return TracerProvider()
}

func (t *modelTraceTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	ctx := req.Context()
	tracer := t.provider().Tracer("model-api")

	parentSpan := trace.SpanFromContext(ctx)

	operationName := modelOperationName(req.URL.Path)
	spanName := t.system + "." + modelSpanSuffix(operationName)

	spanAttrs := []attribute.KeyValue{
		attribute.String("gen_ai.system", t.system),
		attribute.String("gen_ai.operation.name", operationName),
		attribute.String("http.method", req.Method),
		attribute.String("http.url", req.URL.String()),
	}

	ctx, span := tracer.Start(ctx, spanName, trace.WithAttributes(spanAttrs...))
	defer span.End()
	// Tracing off: pass the call through without reading either body.
	if !span.IsRecording() {
		return t.base.RoundTrip(req)
	}

	// Read and restore request body
	var requestBody []byte
	if req.Body != nil {
		var err error
		requestBody, err = io.ReadAll(req.Body)
		if err != nil {
			span.RecordError(err)
			span.SetStatus(codes.Error, "failed to read request body")
			return t.base.RoundTrip(req)
		}
		req.Body = io.NopCloser(bytes.NewBuffer(requestBody))
	}

	// A streamed response must not be buffered (see below).
	isStreaming := len(requestBody) > 0 && extractFieldBool(requestBody, "stream")

	// One capture decision per call covers the prompt, the completion and the
	// raw response body. The marker keeps content-free spans diagnosable
	// without storing any user or document text.
	captureContent := CaptureLLMContent(ctx)
	if !captureContent {
		span.SetAttributes(attribute.Bool("observability.content_captured", false))
	}

	// The model is in the body for the OpenAI API, and in the URL for APIs
	// that name it there (/openai/deployments/{name}/...).
	model := extractField(requestBody, "model")
	if model == "" {
		model = extractDeployment(req.URL.Path)
	}
	if model != "" {
		span.SetAttributes(attribute.String("gen_ai.request.model", model))
	}
	if len(requestBody) > 0 {
		if captureContent {
			if prompt := extractPrompt(requestBody); prompt != "" {
				span.SetAttributes(attribute.String("gen_ai.prompt", prompt))
			}
		}
	}

	req = req.WithContext(ctx)

	resp, err := t.base.RoundTrip(req)
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		return resp, err
	}

	if v := resp.Header.Get("x-ratelimit-remaining-tokens"); v != "" {
		span.SetAttributes(attribute.String("gen_ai.ratelimit.remaining_tokens", v))
	}
	if v := resp.Header.Get("x-ratelimit-remaining-requests"); v != "" {
		span.SetAttributes(attribute.String("gen_ai.ratelimit.remaining_requests", v))
	}

	if resp.StatusCode >= 400 {
		span.SetStatus(codes.Error, fmt.Sprintf("HTTP %d", resp.StatusCode))
		span.SetAttributes(attribute.Int("http.status_code", resp.StatusCode))
	} else {
		span.SetStatus(codes.Ok, "")
		span.SetAttributes(attribute.Int("http.status_code", resp.StatusCode))
	}

	// For streaming requests, return immediately without reading the body.
	// The caller reads the body as an SSE stream; buffering it here would
	// block until generation completes and break incremental delivery.
	if isStreaming {
		return resp, nil
	}

	var responseBody []byte
	if resp.Body != nil {
		responseBody, err = io.ReadAll(resp.Body)
		if err != nil {
			span.RecordError(err)
			span.SetStatus(codes.Error, "failed to read response body")
		} else {
			resp.Body = io.NopCloser(bytes.NewBuffer(responseBody))
		}
	}

	if len(responseBody) > 0 {
		completion, usage := extractCompletion(responseBody)
		// The extracted completion is model output derived from user questions
		// and document text, so it follows the same opt-in policy as the
		// prompt and the raw response body below. Token usage and the other
		// metadata attributes are always exported.
		if completion != "" && captureContent {
			span.SetAttributes(attribute.String("gen_ai.completion", completion))
		}
		if usage.inputTokens > 0 || usage.outputTokens > 0 {
			span.SetAttributes(
				attribute.Int64("gen_ai.usage.prompt_tokens", int64(usage.inputTokens)),
				attribute.Int64("gen_ai.usage.completion_tokens", int64(usage.outputTokens)),
				attribute.Int64("gen_ai.usage.total_tokens", int64(usage.totalTokens)),
			)
			// Propagate to the parent span for aggregation in LangSmith's thread view.
			if parentSpan.SpanContext().IsValid() && parentSpan.IsRecording() {
				parentSpan.SetAttributes(
					attribute.Int64("gen_ai.usage.prompt_tokens", int64(usage.inputTokens)),
					attribute.Int64("gen_ai.usage.completion_tokens", int64(usage.outputTokens)),
					attribute.Int64("gen_ai.usage.total_tokens", int64(usage.totalTokens)),
				)
			}
		}
		if captureContent {
			span.SetAttributes(attribute.String("gen_ai.response.body", string(responseBody)))
		}
	}

	return resp, nil
}

// modelSpanSuffix is the span name after the system prefix for a gen_ai
// operation name.
func modelSpanSuffix(operation string) string {
	if operation == "chat" {
		return "chat.completion"
	}
	return operation
}

// modelOperationName returns the gen_ai operation name for an API path.
func modelOperationName(path string) string {
	if strings.Contains(path, "/chat/completions") {
		return "chat"
	}
	if strings.Contains(path, "/embeddings") {
		return "embedding"
	}
	if strings.Contains(path, "/completions") {
		return "completion"
	}
	return "request"
}

// extractDeployment extracts the model (deployment) name from a URL path of
// the form /openai/deployments/{name}/chat/completions, or "" when the path
// has no such segment.
func extractDeployment(path string) string {
	const prefix = "/openai/deployments/"
	idx := strings.Index(path, prefix)
	if idx < 0 {
		return ""
	}
	rest := path[idx+len(prefix):]
	if slashIdx := strings.Index(rest, "/"); slashIdx > 0 {
		return rest[:slashIdx]
	}
	return rest
}

// extractPrompt formats all messages from a chat completion request body as a plain
// string suitable for gen_ai.prompt: "[role] content\n[role] content".
// For embeddings requests it returns the input text.
func extractPrompt(body []byte) string {
	var req map[string]any
	if err := json.Unmarshal(body, &req); err != nil {
		return ""
	}

	messages, ok := req["messages"].([]any)
	if !ok {
		if input, ok := req["input"].([]any); ok {
			var parts []string
			for _, v := range input {
				if s, ok := v.(string); ok {
					parts = append(parts, s)
				}
			}
			return strings.Join(parts, "\n")
		}
		if input, ok := req["input"].(string); ok {
			return input
		}
		return ""
	}

	var parts []string
	for _, msg := range messages {
		m, ok := msg.(map[string]any)
		if !ok {
			continue
		}
		role, _ := m["role"].(string)
		content, _ := m["content"].(string)
		if list, ok := m["content"].([]any); ok {
			content = textOfParts(list)
		}
		if content != "" {
			parts = append(parts, fmt.Sprintf("[%s] %s", role, content))
		}
	}
	return strings.Join(parts, "\n")
}

// textOfParts is the text of a message sent in parts, with a mark where an
// image was: its data is not for a trace.
func textOfParts(parts []any) string {
	var out []string
	for _, p := range parts {
		m, _ := p.(map[string]any)
		if text, ok := m["text"].(string); ok {
			out = append(out, text)
		} else if m["type"] == "image_url" {
			out = append(out, "[image]")
		}
	}
	return strings.Join(out, "\n")
}

// extractFieldBool extracts a top-level boolean field from JSON.
func extractFieldBool(body []byte, field string) bool {
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil {
		return false
	}
	v, ok := m[field].(bool)
	return ok && v
}

// extractField extracts a top-level string field from JSON.
func extractField(body []byte, field string) string {
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil {
		return ""
	}
	if v, ok := m[field].(string); ok {
		return v
	}
	return ""
}

type tokenUsage struct {
	inputTokens  int
	outputTokens int
	totalTokens  int
}

// extractCompletion extracts the completion text and token usage from a response body.
func extractCompletion(body []byte) (string, tokenUsage) {
	var resp map[string]any
	if err := json.Unmarshal(body, &resp); err != nil {
		return "", tokenUsage{}
	}

	var completion string
	var usage tokenUsage

	if choices, ok := resp["choices"].([]any); ok && len(choices) > 0 {
		if choice, ok := choices[0].(map[string]any); ok {
			if message, ok := choice["message"].(map[string]any); ok {
				if content, ok := message["content"].(string); ok {
					completion = content
				}
			}
			// Legacy completions
			if text, ok := choice["text"].(string); ok {
				completion = text
			}
		}
	}

	// Embeddings response — just note the data count
	if data, ok := resp["data"].([]any); ok && len(data) > 0 {
		completion = fmt.Sprintf("[%d embeddings returned]", len(data))
	}

	if u, ok := resp["usage"].(map[string]any); ok {
		if v, ok := u["prompt_tokens"].(float64); ok {
			usage.inputTokens = int(v)
		}
		if v, ok := u["completion_tokens"].(float64); ok {
			usage.outputTokens = int(v)
		}
		if v, ok := u["total_tokens"].(float64); ok {
			usage.totalTokens = int(v)
		}
	}

	return completion, usage
}
