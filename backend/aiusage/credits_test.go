package aiusage

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"testing"

	"github.com/Jumpst3r/amberglow/backend/db"
)

func TestWorstCostTakesTheDearerInputMeter(t *testing.T) {
	withTestRates(t)
	withPricingEnv(t, map[string]string{PricingDeploymentsEnv: testDeployments})
	// Cache writes (2.75) cost more than plain input (2.20): 10K input
	// written to the cache and 1K output is (10×2.75 + 1×13.20) / 1000 USD.
	got, ok := worstCost("llm-heavy", PricedUsage{InputTokens: 10_000, OutputTokens: 1_000})
	if !ok || got != 40_700 {
		t.Fatalf("worstCost = %d, %v; want 40700", got, ok)
	}
	// An embedding model has no cache meter: plain input it is.
	if got, _ := worstCost("embeddings", PricedUsage{InputTokens: 1_000_000}); got != 158_000 {
		t.Fatalf("embedding worstCost = %d; want 158000", got)
	}
	if _, ok := worstCost("unknown-model", PricedUsage{InputTokens: 1}); ok {
		t.Fatal("an unpriced model should report !ok")
	}
}

func TestMaxOutputTokens(t *testing.T) {
	t.Setenv(MaxOutputTokensEnv, "")
	if got := MaxOutputTokens(); got != defaultMaxOutputTokens {
		t.Fatalf("default = %d", got)
	}
	t.Setenv(MaxOutputTokensEnv, "2048")
	if got := MaxOutputTokens(); got != 2048 {
		t.Fatalf("configured = %d", got)
	}
}

func TestHoldLeavesUnlimitedCallsAlone(t *testing.T) {
	// "system" (no attribution) is never limited, and needs no database.
	release, err := Hold(context.Background(), "llm-heavy", PricedUsage{InputTokens: 1 << 30})
	if err != nil || release == nil {
		t.Fatalf("Hold: release nil = %t, err = %v", release == nil, err)
	}
	release()
	if Limited(context.Background()) {
		t.Fatal("an unattributed call should not be limited")
	}
}

func TestHoldEnforcesTheAllowance(t *testing.T) {
	dsn := os.Getenv("TEST_POSTGRES_URL")
	if dsn == "" {
		t.Skip("TEST_POSTGRES_URL not set; skipping database integration test")
	}
	if db.DB == nil {
		if err := db.Connect(dsn); err != nil {
			t.Fatal(err)
		}
	}
	withTestRates(t)
	withPricingEnv(t, map[string]string{PricingDeploymentsEnv: testDeployments})
	t.Setenv(MaxOutputTokensEnv, "")
	const user = "aiusage-credits@example.test"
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
	// 100 credits is 0.1 of the currency: 100,000 micros.
	credits := int64(100)
	if err := db.SetUserLimits(user, db.UserLimits{MonthlyAICredits: &credits}); err != nil {
		t.Fatal(err)
	}
	ctx := WithAttribution(context.Background(), user, "test", "")
	if !Limited(ctx) {
		t.Fatal("an account with an allowance should be limited")
	}

	// A full-size answer (8192 output tokens at 13.20/M is 108,134 micros)
	// does not fit in 100,000.
	if _, err := Hold(ctx, "llm-heavy", PricedUsage{InputTokens: 1_000, OutputTokens: int64(MaxOutputTokens())}); !errors.Is(err, ErrAICreditsExhausted) {
		t.Fatalf("oversized hold: %v; want ErrAICreditsExhausted", err)
	}
	// A small call fits, and holds its cost until it is released.
	release, err := Hold(ctx, "llm-light", PricedUsage{InputTokens: 1_000, OutputTokens: 1_000})
	if err != nil {
		t.Fatalf("small hold: %v", err)
	}
	var held int64
	if err := db.DB.QueryRow(`SELECT COALESCE(SUM(cost_micros), 0) FROM ai_credit_holds WHERE user_id = $1`, user).Scan(&held); err != nil || held == 0 {
		t.Fatalf("held = %d, %v", held, err)
	}
	release()
	if err := db.DB.QueryRow(`SELECT COUNT(*) FROM ai_credit_holds WHERE user_id = $1`, user).Scan(&held); err != nil || held != 0 {
		t.Fatalf("holds after release = %d, %v", held, err)
	}

	// Fits judges what is left, holds counted, against a reserve: the door
	// check for a request whose main call needs that much.
	if ok, left, err := Fits(ctx, user, 50_000); !ok || left != 100_000 || err != nil {
		t.Fatalf("Fits(50k) = %v, %d, %v; want true with 100000 left", ok, left, err)
	}
	release, err = Hold(ctx, "llm-light", PricedUsage{InputTokens: 1_000, OutputTokens: 1_000})
	if err != nil {
		t.Fatal(err)
	}
	if ok, left, _ := Fits(ctx, user, 100_000); ok || left >= 100_000 {
		t.Fatalf("Fits(100k) with a hold in force = %v, %d; want false", ok, left)
	}
	release()
	// A refused hold says how much was left.
	_, err = Hold(ctx, "llm-heavy", PricedUsage{InputTokens: 1_000, OutputTokens: int64(MaxOutputTokens())})
	var short *db.CreditsShortError
	if !errors.As(err, &short) || short.LeftMicros != 100_000 {
		t.Fatalf("refusal = %v; want a CreditsShortError with 100000 left", err)
	}

	// Exempt accounts are never held.
	Exempt = func(id string) bool { return id == user }
	t.Cleanup(func() { Exempt = nil })
	if Limited(ctx) {
		t.Fatal("an exempt account should not be limited")
	}
	if ok, _, _ := Fits(ctx, user, 1<<40); !ok {
		t.Fatal("an exempt account should always fit")
	}
}

// withBrokenDatabase points package db at a server that refuses every
// connection, as during an outage.
func withBrokenDatabase(t *testing.T) {
	t.Helper()
	broken, err := sql.Open("postgres", "postgres://nobody@127.0.0.1:1/none?sslmode=disable&connect_timeout=1")
	if err != nil {
		t.Fatal(err)
	}
	prev := db.DB
	db.DB = broken
	t.Cleanup(func() {
		db.DB = prev
		_ = broken.Close()
	})
}

// A credit check whose allowance cannot be read refuses the call with the
// retryable ErrAICreditsUnavailable, never lets it through unlimited and
// never reports the allowance as used up. System calls need no read and go
// ahead.
func TestCreditChecksFailClosed(t *testing.T) {
	withTestRates(t)
	withPricingEnv(t, map[string]string{PricingDeploymentsEnv: testDeployments})
	withBrokenDatabase(t)
	Exempt = nil

	ctx := WithAttribution(context.Background(), "fail-closed-"+t.Name()+"@example.test", "test", "")
	if !Limited(ctx) {
		t.Fatal("an unreadable allowance should bound the call")
	}
	release, err := Hold(ctx, "llm-light", PricedUsage{InputTokens: 10, OutputTokens: 10})
	if !errors.Is(err, ErrAICreditsUnavailable) || errors.Is(err, ErrAICreditsExhausted) {
		t.Fatalf("Hold = %v; want ErrAICreditsUnavailable", err)
	}
	if release == nil {
		t.Fatal("release must never be nil")
	}
	ok, _, err := Fits(ctx, "fail-closed-fits@example.test", 1)
	if ok || !errors.Is(err, ErrAICreditsUnavailable) {
		t.Fatalf("Fits = %v, %v; want false with ErrAICreditsUnavailable", ok, err)
	}

	sys := WithAttribution(context.Background(), "system", "test", "")
	if _, err := Hold(sys, "llm-light", PricedUsage{InputTokens: 10}); err != nil {
		t.Fatalf("a system call needs no allowance: %v", err)
	}
	if ok, _, err := Fits(sys, "system", 1); !ok || err != nil {
		t.Fatalf("Fits(system) = %v, %v", ok, err)
	}
}
