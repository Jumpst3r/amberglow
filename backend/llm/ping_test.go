package llm

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Jumpst3r/amberglow/backend/aiprovider"
)

func TestPingAsksForOneToken(t *testing.T) {
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		bodies = append(bodies, body)
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"O"},"finish_reason":"length"}]}`)
	}))
	defer srv.Close()
	chat, httpClient = aiprovider.OpenAI(srv.URL, ""), srv.Client()
	deploymentHeavy, deploymentLight = "big", "small"

	if err := Ping(context.Background(), "light"); err != nil {
		t.Fatal(err)
	}
	if len(bodies) != 1 || bodies[0]["model"] != "small" || bodies[0]["max_tokens"] != float64(1) {
		t.Errorf("requests = %v, want one for model small with max_tokens 1", bodies)
	}
}

func TestPingRetriesWithoutMaxTokensOnce(t *testing.T) {
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		bodies = append(bodies, body)
		if _, ok := body["max_tokens"]; ok {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":{"message":"Unsupported parameter: 'max_tokens' is not supported with this model. Use 'max_completion_tokens' instead."}}`)
			return
		}
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"OK"}}]}`)
	}))
	defer srv.Close()
	chat, httpClient = testAPI(srv.URL), srv.Client()

	if err := Ping(context.Background(), "heavy"); err != nil {
		t.Fatal(err)
	}
	if len(bodies) != 2 {
		t.Fatalf("%d requests, want 2", len(bodies))
	}
}

func TestPingReportsStatusWithoutRetrying(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	chat, httpClient = testAPI(srv.URL), srv.Client()

	err := Ping(context.Background(), "heavy")
	var se *aiprovider.StatusError
	if !errors.As(err, &se) || se.Status != http.StatusServiceUnavailable || se.Kind != "chat" {
		t.Fatalf("err = %v, want a chat StatusError 503", err)
	}
	if calls != 1 {
		t.Errorf("%d calls, want 1", calls)
	}
}

func TestContextTokensPrefersConfigured(t *testing.T) {
	t.Cleanup(func() { configuredContextTokens = 0; SetDetectedContextTokens(0) })
	configuredContextTokens = 0
	SetDetectedContextTokens(0)
	if ContextTokens() != 0 {
		t.Errorf("unknown window = %d, want 0", ContextTokens())
	}
	SetDetectedContextTokens(4096)
	if ContextTokens() != 4096 {
		t.Errorf("detected window = %d, want 4096", ContextTokens())
	}
	configuredContextTokens = 32768
	if ContextTokens() != 32768 {
		t.Errorf("configured window = %d, want 32768 (it wins)", ContextTokens())
	}
}
