package llm

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/Jumpst3r/amberglow/backend/aiusage"
	"github.com/Jumpst3r/amberglow/backend/db"
)

const okCompletion = `{"choices":[{"message":{"content":"ok"}}],"usage":{"prompt_tokens":7,"completion_tokens":3}}`

func respondOK(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = io.WriteString(w, okCompletion)
}

// A provider's own fields go into every request, without overriding a field
// the request sets itself.
func TestExtraBodyAddsProviderFields(t *testing.T) {
	_, seen := newTestServer(t, respondOK)
	chat.ExtraBody = map[string]any{
		"prompt_cache_options": map[string]any{"mode": "explicit"},
		"messages":             "must not replace the request's",
	}
	if _, _, err := chatCompletionWithDeployment(context.Background(), []Message{{Role: "user", Content: "hi"}}, "gpt"); err != nil {
		t.Fatal(err)
	}
	body := (*seen)[0]
	opts, _ := body["prompt_cache_options"].(map[string]any)
	if opts["mode"] != "explicit" {
		t.Fatalf("prompt_cache_options = %v", body["prompt_cache_options"])
	}
	if _, isList := body["messages"].([]any); !isList {
		t.Fatalf("messages was overridden: %v", body["messages"])
	}
}

// A deployment that refuses the provider's fields is asked again without
// them, and not sent them again: the fields are an optimisation, never a
// reason for an answer to fail.
func TestRefusedExtraBodyIsDropped(t *testing.T) {
	_, seen := newTestServer(t, func(w http.ResponseWriter) { respondOK(w) })
	chat.ExtraBody = map[string]any{"prompt_cache_options": map[string]any{"mode": "explicit"}}
	refuse := func(w http.ResponseWriter, body map[string]any) bool {
		if _, ok := body["prompt_cache_options"]; !ok {
			return false
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"error":{"message":"Unrecognized request argument supplied: prompt_cache_options"}}`)
		return true
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		*seen = append(*seen, body)
		if refuse(w, body) {
			return
		}
		if body["stream"] == true {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"}}]}\n\ndata: [DONE]\n\n")
			return
		}
		respondOK(w)
	}))
	t.Cleanup(srv.Close)
	extra := chat.ExtraBody
	chat = testAPI(srv.URL)
	chat.ExtraBody = extra
	httpClient = srv.Client()

	if _, _, err := chatCompletionWithDeployment(context.Background(), []Message{{Role: "user", Content: "hi"}}, "gpt"); err != nil {
		t.Fatalf("refused fields should be dropped, not fail the call: %v", err)
	}
	if len(*seen) != 2 {
		t.Fatalf("requests = %d, want the refused one and its retry", len(*seen))
	}
	deltas, _ := chatCompletionStreamWithDeployment(context.Background(), []Message{{Role: "user", Content: "hi"}}, "gpt")
	for d := range deltas {
		if d.Err != nil {
			t.Fatalf("stream: %v", d.Err)
		}
	}
	if len(*seen) != 3 {
		t.Fatalf("requests = %d; the stream should go straight out without the refused fields", len(*seen))
	}
	if _, sent := (*seen)[2]["prompt_cache_options"]; sent {
		t.Fatal("refused fields were sent again")
	}
}

// A call that is not charged to a limited account is sent as it always was.
func TestUnlimitedCallHasNoOutputBound(t *testing.T) {
	_, seen := newTestServer(t, respondOK)
	if _, _, err := chatCompletionWithDeployment(context.Background(), []Message{{Role: "user", Content: "hi"}}, "gpt"); err != nil {
		t.Fatal(err)
	}
	if _, ok := (*seen)[0]["max_completion_tokens"]; ok {
		t.Fatalf("unlimited call sent max_completion_tokens: %v", (*seen)[0])
	}
}

// A limited account's call is bounded, and refused once its allowance cannot
// cover it, without reaching the provider.
func TestLimitedCallIsBoundedAndRefused(t *testing.T) {
	dsn := os.Getenv("TEST_POSTGRES_URL")
	if dsn == "" {
		t.Skip("TEST_POSTGRES_URL not set; skipping database integration test")
	}
	if db.DB == nil {
		if err := db.Connect(dsn); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv(aiusage.PricingOverridesEnv, `{"gpt":{"input_per_m":1,"output_per_m":10}}`)
	t.Setenv(aiusage.MaxOutputTokensEnv, "1000")
	aiusage.ResetPricingForTest()
	t.Cleanup(aiusage.ResetPricingForTest)

	const user = "llm-credits@example.test"
	cleanup := func() {
		for _, q := range []string{
			`DELETE FROM ai_usage_events WHERE charged_user_id = $1`,
			`DELETE FROM ai_credit_holds WHERE user_id = $1`,
			`DELETE FROM users WHERE user_id = $1`,
		} {
			_, _ = db.DB.Exec(q, user)
		}
	}
	cleanup()
	t.Cleanup(cleanup)
	if _, _, err := db.UpsertUser(user, user, true); err != nil {
		t.Fatal(err)
	}
	// 20 credits = 20,000 micros; a call bounded at 1,000 output tokens can
	// cost 10,000 plus its input.
	credits := int64(20)
	if err := db.SetUserLimits(user, db.UserLimits{MonthlyAICredits: &credits}); err != nil {
		t.Fatal(err)
	}
	ctx := aiusage.WithAttribution(context.Background(), user, "test", "")

	_, seen := newTestServer(t, respondOK)
	if _, _, err := chatCompletionWithDeployment(ctx, []Message{{Role: "user", Content: "hi"}}, "gpt"); err != nil {
		t.Fatal(err)
	}
	if got := (*seen)[0]["max_completion_tokens"]; got != float64(1000) {
		t.Fatalf("max_completion_tokens = %v, want 1000", got)
	}
	var holds int
	if err := db.DB.QueryRow(`SELECT COUNT(*) FROM ai_credit_holds WHERE user_id = $1`, user).Scan(&holds); err != nil || holds != 0 {
		t.Fatalf("holds after the call = %d, %v", holds, err)
	}

	// Most of the allowance spent: the next call no longer fits.
	if _, err := db.DB.Exec(`INSERT INTO ai_usage_events (charged_user_id, provider, estimated_cost_micros) VALUES ($1, 'test', 15000)`, user); err != nil {
		t.Fatal(err)
	}
	if _, _, err := chatCompletionWithDeployment(ctx, []Message{{Role: "user", Content: "hi"}}, "gpt"); !errors.Is(err, aiusage.ErrAICreditsExhausted) {
		t.Fatalf("err = %v, want ErrAICreditsExhausted", err)
	}
	deltas, _ := chatCompletionStreamWithDeployment(ctx, []Message{{Role: "user", Content: "hi"}}, "gpt")
	var streamErr error
	for d := range deltas {
		if d.Err != nil {
			streamErr = d.Err
		}
	}
	if !errors.Is(streamErr, aiusage.ErrAICreditsExhausted) {
		t.Fatalf("stream err = %v, want ErrAICreditsExhausted", streamErr)
	}
	if len(*seen) != 1 {
		t.Fatalf("provider saw %d requests, want only the first", len(*seen))
	}
}

// A stream that ends before the provider's usage chunk (the reader stopped
// it, the connection dropped) is still charged: an estimate from the prompt's
// size and the text that arrived, recorded before its hold is released.
func TestStreamWithoutUsageIsChargedAnEstimate(t *testing.T) {
	dsn := os.Getenv("TEST_POSTGRES_URL")
	if dsn == "" {
		t.Skip("TEST_POSTGRES_URL not set; skipping database integration test")
	}
	if db.DB == nil {
		if err := db.Connect(dsn); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv(aiusage.PricingOverridesEnv, `{"gpt":{"input_per_m":1,"output_per_m":10}}`)
	aiusage.ResetPricingForTest()
	t.Cleanup(aiusage.ResetPricingForTest)
	const user = "llm-stream-estimate@example.test"
	cleanup := func() { _, _ = db.DB.Exec(`DELETE FROM ai_usage_events WHERE charged_user_id = $1`, user) }
	cleanup()
	t.Cleanup(cleanup)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		// 30 bytes of answer, then the stream ends with no usage chunk.
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"012345678901234567890123456789\"}}]}\n\n")
	}))
	t.Cleanup(srv.Close)
	prev, prevClient := chat, httpClient
	t.Cleanup(func() { chat, httpClient = prev, prevClient })
	chat, httpClient = testAPI(srv.URL), srv.Client()

	ctx := aiusage.WithAttribution(context.Background(), user, "test", "")
	deltas, _ := chatCompletionStreamWithDeployment(ctx, []Message{{Role: "user", Content: "hi"}}, "gpt")
	for range deltas {
	}
	var in, out int64
	var basis string
	if err := db.DB.QueryRow(`SELECT input_tokens, output_tokens, cost_basis FROM ai_usage_events WHERE charged_user_id = $1`, user).
		Scan(&in, &out, &basis); err != nil {
		t.Fatalf("no usage recorded for a stream without a usage chunk: %v", err)
	}
	// The answer's 30 bytes, plus whatever the clock allows for thinking
	// before them (next to nothing against a local server).
	if basis != db.CostBasisEstimate || out < aiusage.EstimateTokens(30) || out > aiusage.EstimateTokens(30)+50 || in <= 0 {
		t.Fatalf("recorded in=%d out=%d basis=%q; want an estimate of %d output tokens", in, out, basis, aiusage.EstimateTokens(30))
	}

	// A stream that reports its usage is recorded once, exactly.
	cleanup()
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"}}]}\n\n"+
			"data: {\"choices\":[],\"usage\":{\"prompt_tokens\":7,\"completion_tokens\":3,\"total_tokens\":10}}\n\ndata: [DONE]\n\n")
	}))
	t.Cleanup(srv2.Close)
	chat, httpClient = testAPI(srv2.URL), srv2.Client()
	deltas, _ = chatCompletionStreamWithDeployment(ctx, []Message{{Role: "user", Content: "hi"}}, "gpt")
	for range deltas {
	}
	rows := 0
	if err := db.DB.QueryRow(`SELECT COUNT(*) FROM ai_usage_events WHERE charged_user_id = $1 AND cost_basis = $2`, user, db.CostBasisExact).Scan(&rows); err != nil || rows != 1 {
		t.Fatalf("exact rows = %d, %v", rows, err)
	}
	if err := db.DB.QueryRow(`SELECT COUNT(*) FROM ai_usage_events WHERE charged_user_id = $1`, user).Scan(&rows); err != nil || rows != 1 {
		t.Fatalf("rows = %d, %v; want no estimate beside the reported usage", rows, err)
	}
}
