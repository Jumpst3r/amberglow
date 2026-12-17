package llm

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Jumpst3r/amberglow/backend/aiusage"
	"github.com/Jumpst3r/amberglow/backend/db"
)

func TestReasoningEstimate(t *testing.T) {
	// Two seconds before the first visible token: at most 400 tokens of
	// thinking, within the bound.
	if got := reasoningEstimate("", 2*time.Second, 0, 0, 1000); got != 400 {
		t.Fatalf("time-based = %d, want 400", got)
	}
	if got := reasoningEstimate("", 20*time.Second, 0, 0, 1000); got != 1000 {
		t.Fatalf("bounded = %d, want 1000", got)
	}
	// Streamed thinking text counts when it says more than the clock.
	if got := reasoningEstimate("high", 0, 3000, 0, 5000); got != aiusage.EstimateTokens(3000) {
		t.Fatalf("from text = %d", got)
	}
	if got := reasoningEstimate("", 0, 0, 37, 5000); got != 37 {
		t.Fatalf("from chunks = %d", got)
	}
	if got := reasoningEstimate("none", time.Minute, 100, 10, 5000); got != 0 {
		t.Fatalf("effort none = %d, want 0", got)
	}
}

// connectLedger points package db at the test database, skipping without one.
func connectLedger(t *testing.T) {
	t.Helper()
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
}

// limitedUser creates an account with an allowance and returns a context
// charged to it.
func limitedUser(t *testing.T, user string) context.Context {
	t.Helper()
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
	credits := int64(1000)
	if err := db.SetUserLimits(user, db.UserLimits{MonthlyAICredits: &credits}); err != nil {
		t.Fatal(err)
	}
	return aiusage.WithAttribution(context.Background(), user, "test", "")
}

type ledgerRow struct {
	in, out int64
	basis   string
}

// waitForLedger polls until user has n usage rows, and returns them.
func waitForLedger(t *testing.T, user string, n int) []ledgerRow {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		rows, err := db.DB.Query(`SELECT input_tokens, output_tokens, cost_basis FROM ai_usage_events WHERE charged_user_id = $1 ORDER BY id`, user)
		if err != nil {
			t.Fatal(err)
		}
		var out []ledgerRow
		for rows.Next() {
			var r ledgerRow
			if err := rows.Scan(&r.in, &r.out, &r.basis); err != nil {
				t.Fatal(err)
			}
			out = append(out, r)
		}
		rows.Close()
		if len(out) >= n || time.Now().After(deadline) {
			return out
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func holdsOf(t *testing.T, user string) int {
	t.Helper()
	var n int
	if err := db.DB.QueryRow(`SELECT COUNT(*) FROM ai_credit_holds WHERE user_id = $1`, user).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// A caller that gives up on a completion gets its answer back at once, but
// the completion is still read to the end: its real usage is recorded, and
// its hold stays until then.
func TestCancelledCompletionIsStillRecorded(t *testing.T) {
	connectLedger(t)
	const user = "llm-cancelled@example.test"
	ctx := limitedUser(t, user)

	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		<-release
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"late"}}],"usage":{"prompt_tokens":11,"completion_tokens":222,"total_tokens":233}}`)
	}))
	t.Cleanup(srv.Close)
	prev, prevClient := chat, httpClient
	t.Cleanup(func() { chat, httpClient = prev, prevClient })
	chat, httpClient = testAPI(srv.URL), srv.Client()

	callCtx, cancel := context.WithCancel(ctx)
	go func() {
		time.Sleep(50 * time.Millisecond)
		cancel()
	}()
	start := time.Now()
	_, _, err := chatCompletionWithDeployment(callCtx, []Message{{Role: "user", Content: "hi"}}, "gpt")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatalf("the cancelled caller waited %s for the completion", time.Since(start))
	}
	if holdsOf(t, user) != 1 {
		t.Fatal("the hold should stay while the completion is still running")
	}
	close(release)

	rows := waitForLedger(t, user, 1)
	if len(rows) != 1 || rows[0].in != 11 || rows[0].out != 222 || rows[0].basis != db.CostBasisExact {
		t.Fatalf("ledger = %+v; want the provider's exact usage", rows)
	}
	deadline := time.Now().Add(2 * time.Second)
	for holdsOf(t, user) != 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if holdsOf(t, user) != 0 {
		t.Fatal("hold not released after the completion was recorded")
	}
}

// A request the provider received whose response never arrives is charged
// what its hold assumed: the prompt estimate and the whole output bound.
func TestLostCompletionIsChargedItsBound(t *testing.T) {
	connectLedger(t)
	const user = "llm-lost@example.test"
	ctx := limitedUser(t, user)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		// The connection drops after the request went in.
		hj, ok := w.(http.Hijacker)
		if !ok {
			t.Error("no hijacker")
			return
		}
		conn, _, err := hj.Hijack()
		if err == nil {
			_ = conn.Close()
		}
	}))
	t.Cleanup(srv.Close)
	prev, prevClient := chat, httpClient
	t.Cleanup(func() { chat, httpClient = prev, prevClient })
	chat, httpClient = testAPI(srv.URL), srv.Client()

	if _, _, err := chatCompletionWithDeployment(ctx, []Message{{Role: "user", Content: "hi"}}, "gpt"); err == nil {
		t.Fatal("a dropped connection should fail the call")
	}
	rows := waitForLedger(t, user, 1)
	if len(rows) != 1 || rows[0].out != 1000 || rows[0].in <= 0 || rows[0].basis != db.CostBasisEstimate {
		t.Fatalf("ledger = %+v; want one estimate of 1000 output tokens", rows)
	}

	// A refusal with a status is not billed, and records nothing.
	_, _ = db.DB.Exec(`DELETE FROM ai_usage_events WHERE charged_user_id = $1`, user)
	refuse := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"error":{"message":"bad"}}`)
	}))
	t.Cleanup(refuse.Close)
	chat, httpClient = testAPI(refuse.URL), refuse.Client()
	if _, _, err := chatCompletionWithDeployment(ctx, []Message{{Role: "user", Content: "hi"}}, "gpt"); err == nil {
		t.Fatal("a 400 should fail the call")
	}
	time.Sleep(100 * time.Millisecond)
	if rows := waitForLedger(t, user, 0); len(rows) != 0 {
		t.Fatalf("a refused request was charged: %+v", rows)
	}
}

// A stream the reader stops while the model is still thinking is charged for
// the thinking too, not only for the text it showed.
func TestStoppedStreamCountsThinking(t *testing.T) {
	connectLedger(t)
	const user = "llm-stopped-thinking@example.test"
	ctx := limitedUser(t, user)

	thinking := strings.Repeat("hmm, ", 120) // 600 bytes
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"reasoning_content\":\""+thinking+"\"}}]}\n\n")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"Par\"}}]}\n\n")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	t.Cleanup(srv.Close)
	prev, prevClient := chat, httpClient
	t.Cleanup(func() { chat, httpClient = prev, prevClient })
	chat, httpClient = testAPI(srv.URL), srv.Client()

	streamCtx, stop := context.WithCancel(ctx)
	deltas, _ := chatCompletionStreamWithDeployment(streamCtx, []Message{{Role: "user", Content: "hi"}}, "gpt")
	for d := range deltas {
		if d.Content != "" {
			stop() // the reader presses stop after the first words
		}
	}
	stop()
	rows := waitForLedger(t, user, 1)
	want := aiusage.EstimateTokens(3) + aiusage.EstimateTokens(len(thinking))
	if len(rows) != 1 || rows[0].basis != db.CostBasisEstimate || rows[0].out < want {
		t.Fatalf("ledger = %+v; want an estimate of at least %d output tokens (answer and thinking)", rows, want)
	}
	if rows[0].out > 1000 {
		t.Fatalf("estimate %d passes the output bound", rows[0].out)
	}
}
