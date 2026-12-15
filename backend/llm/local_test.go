package llm

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

// recordingServer answers every chat request and records its body.
func recordingServer(t *testing.T, stream bool) *[]map[string]any {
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
		if stream {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"}}]}\n\ndata: [DONE]\n\n")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"ok"}}]}`)
	}))
	t.Cleanup(srv.Close)
	chat = testAPI(srv.URL)
	httpClient = srv.Client()
	reasoningEffortUnsupported = sync.Map{}
	return &seen
}

func withOllama(t *testing.T, on bool, contextTokens int) {
	t.Helper()
	prevOllama, prevCfg, prevDetected := IsOllama(), configuredContextTokens, detectedContextTokens.Load()
	SetOllama(on)
	configuredContextTokens = contextTokens
	detectedContextTokens.Store(0)
	t.Cleanup(func() {
		SetOllama(prevOllama)
		configuredContextTokens = prevCfg
		detectedContextTokens.Store(prevDetected)
	})
}

func TestLocalTuningOnlyOnOllama(t *testing.T) {
	for _, tc := range []struct {
		name       string
		ollama     bool
		effort     string
		wantEffort string
		wantMax    any // nil: not sent
	}{
		{"hosted minimal unchanged", false, "minimal", "minimal", nil},
		{"hosted low unchanged", false, "low", "low", nil},
		{"ollama minimal thinks not", true, "minimal", "none", float64(8192)},
		{"ollama none stays", true, "none", "none", float64(8192)},
		{"ollama low kept", true, "low", "low", float64(8192)},
	} {
		for _, stream := range []bool{false, true} {
			t.Run(tc.name, func(t *testing.T) {
				withOllama(t, tc.ollama, 32768)
				seen := recordingServer(t, stream)
				msgs := []Message{{Role: "user", Content: "hi"}}
				if stream {
					deltas, _ := chatCompletionStreamWithDeployment(context.Background(), msgs, "m", WithReasoningEffort(tc.effort))
					for range deltas {
					}
				} else if _, _, err := chatCompletionWithDeployment(context.Background(), msgs, "m", WithReasoningEffort(tc.effort)); err != nil {
					t.Fatal(err)
				}
				if len(*seen) != 1 {
					t.Fatalf("requests = %d, want 1", len(*seen))
				}
				body := (*seen)[0]
				if got := body["reasoning_effort"]; got != tc.wantEffort {
					t.Errorf("reasoning_effort = %v, want %q", got, tc.wantEffort)
				}
				if got := body["max_tokens"]; got != tc.wantMax {
					t.Errorf("max_tokens = %v, want %v", got, tc.wantMax)
				}
			})
		}
	}
}

func TestLocalMaxTokens(t *testing.T) {
	for _, tc := range []struct {
		ollama   bool
		ctx, req int
		want     int
	}{
		{false, 32768, 0, 0},    // hosted: no limit added
		{true, 32768, 0, 8192},  // a quarter of the window
		{true, 131072, 0, 8192}, // bounded above
		{true, 4096, 0, 2048},   // bounded below
		{true, 16384, 0, 4096},
		{true, 0, 0, 8192},      // window unknown
		{true, 32768, 300, 300}, // a caller's own limit wins
	} {
		withOllama(t, tc.ollama, tc.ctx)
		if got := localMaxTokens(tc.req); got != tc.want {
			t.Errorf("ollama=%v ctx=%d req=%d: got %d, want %d", tc.ollama, tc.ctx, tc.req, got, tc.want)
		}
	}
}
