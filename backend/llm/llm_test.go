package llm

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/Jumpst3r/amberglow/backend/aiprovider"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// unrecognizedArgumentBody is the 400 Azure OpenAI answers with when a
// deployment or api-version does not know the reasoning_effort field.
const unrecognizedArgumentBody = `{
  "error": {
    "message": "Unrecognized request argument supplied: reasoning_effort",
    "type": "invalid_request_error",
    "param": null,
    "code": null
  }
}`

// newTestServer stands in for the chat API, rejecting any request that carries
// reasoning_effort and recording every body it received.
func newTestServer(t *testing.T, respond func(w http.ResponseWriter)) (*httptest.Server, *[]map[string]any) {
	t.Helper()

	var mu sync.Mutex
	var seen []map[string]any

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Errorf("unmarshal request: %v", err)
		}
		mu.Lock()
		seen = append(seen, body)
		mu.Unlock()

		if _, ok := body["reasoning_effort"]; ok {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, unrecognizedArgumentBody)
			return
		}
		respond(w)
	}))
	t.Cleanup(srv.Close)

	chat = testAPI(srv.URL)
	httpClient = srv.Client()
	reasoningEffortUnsupported = sync.Map{}
	extraBodyRefused = sync.Map{}

	return srv, &seen
}

func TestChatCompletionRetriesWithoutReasoningEffort(t *testing.T) {
	_, seen := newTestServer(t, func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"revised"}}],"usage":{"prompt_tokens":7,"completion_tokens":3}}`)
	})

	content, usage, err := chatCompletionWithDeployment(context.Background(),
		[]Message{{Role: "user", Content: "hi"}}, "gpt-chat", WithReasoningEffort("high"))
	if err != nil {
		t.Fatalf("chatCompletionWithDeployment: %v", err)
	}
	if content != "revised" {
		t.Fatalf("content = %q, want %q", content, "revised")
	}
	if usage.PromptTokens != 7 || usage.CompletionTokens != 3 {
		t.Fatalf("usage = %+v, want {7 3}", usage)
	}

	if len(*seen) != 2 {
		t.Fatalf("got %d requests, want 2 (rejected + retry)", len(*seen))
	}
	if _, ok := (*seen)[0]["reasoning_effort"]; !ok {
		t.Error("first request should carry reasoning_effort")
	}
	if _, ok := (*seen)[1]["reasoning_effort"]; ok {
		t.Error("retry should drop reasoning_effort")
	}
}

func TestChatCompletionStreamRetriesWithoutReasoningEffort(t *testing.T) {
	_, seen := newTestServer(t, func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"hel\"}}]}\n")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"lo\"}}],\"usage\":{\"prompt_tokens\":5,\"completion_tokens\":2}}\n")
		_, _ = io.WriteString(w, "data: [DONE]\n")
	})

	deltaCh, usageCh := chatCompletionStreamWithDeployment(context.Background(),
		[]Message{{Role: "user", Content: "hi"}}, "gpt-chat", WithReasoningEffort("high"))

	var got strings.Builder
	for d := range deltaCh {
		if d.Err != nil {
			t.Fatalf("stream error: %v", d.Err)
		}
		got.WriteString(d.Content)
	}
	if got.String() != "hello" {
		t.Fatalf("content = %q, want %q", got.String(), "hello")
	}
	if usage := <-usageCh; usage.PromptTokens != 5 {
		t.Fatalf("usage = %+v, want prompt_tokens 5", usage)
	}

	if len(*seen) != 2 {
		t.Fatalf("got %d requests, want 2 (rejected + retry)", len(*seen))
	}
	if _, ok := (*seen)[1]["reasoning_effort"]; ok {
		t.Error("retry should drop reasoning_effort")
	}
}

// Once a deployment has refused an effort, later requests leave it out: the
// refusal costs one failed round trip per process, not one per answer. A
// different effort, or a different deployment, is still tried.
func TestReasoningEffortRefusalIsRemembered(t *testing.T) {
	_, seen := newTestServer(t, func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"ok"}}]}`)
	})
	ask := func(deployment, effort string) {
		t.Helper()
		if _, _, err := chatCompletionWithDeployment(context.Background(),
			[]Message{{Role: "user", Content: "hi"}}, deployment, WithReasoningEffort(effort)); err != nil {
			t.Fatalf("chatCompletionWithDeployment: %v", err)
		}
	}

	ask("gpt-chat", "low") // refused, retried
	ask("gpt-chat", "low") // sent without the field straight away
	if len(*seen) != 3 {
		t.Fatalf("got %d requests after two calls, want 3", len(*seen))
	}
	if _, ok := (*seen)[2]["reasoning_effort"]; ok {
		t.Error("second call should not carry the refused reasoning_effort")
	}

	deltaCh, _ := chatCompletionStreamWithDeployment(context.Background(),
		[]Message{{Role: "user", Content: "hi"}}, "gpt-chat", WithReasoningEffort("low"))
	for range deltaCh {
	}
	if len(*seen) != 4 {
		t.Fatalf("got %d requests after the streamed call, want 4", len(*seen))
	}

	ask("gpt-chat", "high") // another effort is its own question
	ask("gpt-other", "low") // so is another deployment
	if len(*seen) != 8 {
		t.Fatalf("got %d requests, want 8 (each new pair is tried once)", len(*seen))
	}
}

// A 400 that is not about reasoning_effort must surface as-is rather than
// triggering a pointless second call.
func TestChatCompletionDoesNotRetryUnrelatedErrors(t *testing.T) {
	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"error":{"message":"content filter triggered"}}`)
	}))
	defer srv.Close()

	chat = testAPI(srv.URL)
	httpClient = srv.Client()
	reasoningEffortUnsupported = sync.Map{}

	_, _, err := chatCompletionWithDeployment(context.Background(),
		[]Message{{Role: "user", Content: "hi"}}, "gpt-chat", WithReasoningEffort("high"))
	if err == nil {
		t.Fatal("expected an error")
	}
	if !strings.Contains(err.Error(), "content filter") {
		t.Fatalf("error = %v, want it to mention the content filter", err)
	}
	if calls != 1 {
		t.Fatalf("got %d requests, want 1 (no retry)", calls)
	}
}

func TestReasoningEffortRejected(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
		want   bool
	}{
		{"unrecognized argument", 400, unrecognizedArgumentBody, true},
		{"unknown parameter", 400, `{"error":{"message":"Unknown parameter: 'reasoning_effort'.","code":"unknown_parameter"}}`, true},
		{"unsupported value", 400, `{"error":{"message":"reasoning_effort: unsupported_value","code":"unsupported_value"}}`, true},
		{"unrelated 400", 400, `{"error":{"message":"messages must not be empty"}}`, false},
		{"rate limited", 429, `{"error":{"message":"reasoning_effort"}}`, false},
		{"server error", 500, unrecognizedArgumentBody, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := reasoningEffortRejected(tt.status, []byte(tt.body)); got != tt.want {
				t.Fatalf("reasoningEffortRejected = %v, want %v", got, tt.want)
			}
		})
	}
}

// A deployment that refuses "minimal" (GPT-5.1 and later renamed it "none")
// is asked again with "none" rather than with no effort at all, which would
// give it the deployment's slow default.
func TestRefusedMinimalEffortFallsBackToNone(t *testing.T) {
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		effort, _ := body["reasoning_effort"].(string)
		seen = append(seen, effort)
		w.Header().Set("Content-Type", "application/json")
		if effort == "minimal" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":{"message":"Unsupported value: 'reasoning_effort' does not support 'minimal' with this model.","code":"unsupported_value"}}`)
			return
		}
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"ok"}}]}`)
	}))
	t.Cleanup(srv.Close)
	chat, httpClient = testAPI(srv.URL), srv.Client()
	reasoningEffortUnsupported = sync.Map{}

	for range 2 {
		if _, _, err := chatCompletionWithDeployment(context.Background(),
			[]Message{{Role: "user", Content: "hi"}}, "gpt-new", WithReasoningEffort("minimal")); err != nil {
			t.Fatalf("chat: %v", err)
		}
	}
	if want := []string{"minimal", "none", "none"}; strings.Join(seen, ",") != strings.Join(want, ",") {
		t.Fatalf("efforts sent = %v, want %v", seen, want)
	}
}

// With every rung of the chain refused, the request goes out without the
// field instead of failing.
func TestEffortFallbackChainEndsWithoutField(t *testing.T) {
	_, seen := newTestServer(t, func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"ok"}}]}`)
	})
	if _, _, err := chatCompletionWithDeployment(context.Background(),
		[]Message{{Role: "user", Content: "hi"}}, "gpt-chat", WithReasoningEffort("none")); err != nil {
		t.Fatalf("chat: %v", err)
	}
	var efforts []string
	for _, b := range *seen {
		e, _ := b["reasoning_effort"].(string)
		efforts = append(efforts, e)
	}
	if want := "none,minimal,low,"; strings.Join(efforts, ",") != want {
		t.Fatalf("efforts sent = %q, want %q", strings.Join(efforts, ","), want)
	}
}

// withFastRetries shortens the backoff for the length of a test.
func withFastRetries(t *testing.T) {
	t.Helper()
	base, max := retryBaseDelay, retryMaxDelay
	retryBaseDelay, retryMaxDelay = time.Millisecond, 5*time.Millisecond
	t.Cleanup(func() { retryBaseDelay, retryMaxDelay = base, max })
}

// A rate limit is asked again when the caller opted in, and the answer that
// follows is the one returned.
func TestChatCompletionRetriesRateLimit(t *testing.T) {
	withFastRetries(t)
	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls < 3 {
			w.Header().Set("retry-after-ms", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = io.WriteString(w, `{"error":{"message":"rate limited"}}`)
			return
		}
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"ok"},"finish_reason":"stop"}]}`)
	}))
	defer srv.Close()
	chat, httpClient = testAPI(srv.URL), srv.Client()

	got, _, err := chatCompletionWithDeployment(context.Background(),
		[]Message{{Role: "user", Content: "hi"}}, "gpt", WithRetries(3))
	if err != nil || got != "ok" {
		t.Fatalf("got %q, %v; want ok", got, err)
	}
	if calls != 3 {
		t.Fatalf("got %d requests, want 3", calls)
	}
}

// Without WithRetries a rate limit fails at once.
func TestChatCompletionNoRetriesByDefault(t *testing.T) {
	withFastRetries(t)
	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	chat, httpClient = testAPI(srv.URL), srv.Client()

	if _, _, err := chatCompletionWithDeployment(context.Background(),
		[]Message{{Role: "user", Content: "hi"}}, "gpt"); err == nil {
		t.Fatal("expected an error")
	}
	if calls != 1 {
		t.Fatalf("got %d requests, want 1", calls)
	}
}

// Retries stop after the number asked for.
func TestChatCompletionRetriesAreBounded(t *testing.T) {
	withFastRetries(t)
	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer srv.Close()
	chat, httpClient = testAPI(srv.URL), srv.Client()

	if _, _, err := chatCompletionWithDeployment(context.Background(),
		[]Message{{Role: "user", Content: "hi"}}, "gpt", WithRetries(2)); err == nil {
		t.Fatal("expected an error")
	}
	if calls != 3 {
		t.Fatalf("got %d requests, want 3 (one try and two retries)", calls)
	}
}

// A structured answer cut off at the token limit is an error, not half a JSON
// object; a free-text one is returned as it was.
func TestTruncatedStructuredAnswerIsAnError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"{\"a\": \"b"},"finish_reason":"length"}]}`)
	}))
	defer srv.Close()
	chat, httpClient = testAPI(srv.URL), srv.Client()

	_, _, err := chatCompletionWithDeployment(context.Background(),
		[]Message{{Role: "user", Content: "hi"}}, "gpt", WithResponseFormat(json.RawMessage(`{"type":"json_object"}`)))
	if !errors.Is(err, ErrTruncated) {
		t.Fatalf("err = %v, want ErrTruncated", err)
	}
	got, _, err := chatCompletionWithDeployment(context.Background(),
		[]Message{{Role: "user", Content: "hi"}}, "gpt")
	if err != nil || got == "" {
		t.Fatalf("free text: got %q, %v", got, err)
	}
}

func TestRetryDelayHonoursRetryAfter(t *testing.T) {
	h := http.Header{}
	h.Set("Retry-After", "3")
	if d := retryDelay(0, h); d != 3*time.Second {
		t.Errorf("Retry-After 3: got %s", d)
	}
	h = http.Header{}
	h.Set("retry-after-ms", "250")
	if d := retryDelay(0, h); d != 250*time.Millisecond {
		t.Errorf("retry-after-ms 250: got %s", d)
	}
	h.Set("retry-after-ms", "999999")
	if d := retryDelay(0, h); d != retryMaxDelay {
		t.Errorf("capped: got %s", d)
	}
}

// testAPI is a model-in-URL API at base (Azure OpenAI style) with a key header.
func testAPI(base string) aiprovider.API {
	return aiprovider.API{
		Name:      "azure-openai",
		URL:       func(op, model string) string { return base + "/openai/deployments/" + model + "/" + op },
		Authorize: func(r *http.Request) { r.Header.Set("api-key", "test-key") },
	}
}

// An OpenAI-style API gets the model in the body and a Bearer key.
func TestOpenAIStyleRequest(t *testing.T) {
	var gotPath, gotAuth string
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotAuth = r.URL.Path, r.Header.Get("Authorization")
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"ok"}}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`)
	}))
	t.Cleanup(srv.Close)
	prev, prevClient := chat, httpClient
	t.Cleanup(func() { chat, httpClient = prev, prevClient })
	chat, httpClient = aiprovider.OpenAI(srv.URL+"/v1", "sk-test"), srv.Client()

	got, _, err := chatCompletionWithDeployment(context.Background(), []Message{{Role: "user", Content: "hi"}}, "llama3.1")
	if err != nil || got != "ok" {
		t.Fatalf("answer = %q, %v", got, err)
	}
	if gotPath != "/v1/chat/completions" || gotAuth != "Bearer sk-test" || body["model"] != "llama3.1" {
		t.Errorf("path %q, auth %q, model %v", gotPath, gotAuth, body["model"])
	}
}
