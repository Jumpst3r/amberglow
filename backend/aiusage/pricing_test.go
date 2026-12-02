package aiusage

import (
	"math"
	"testing"
)

func withPricingEnv(t *testing.T, env map[string]string) {
	t.Helper()
	for _, k := range []string{PricingDeploymentsEnv, PricingOverridesEnv, CostCurrencyEnv, CostFXRateEnv} {
		t.Setenv(k, env[k])
	}
	resetPricingForTest()
	t.Cleanup(resetPricingForTest)
}

const prodDeployments = `{"llm-heavy":"gpt-5.6-terra@DataZoneStandard","llm-light":"gpt-5.6-luna@DataZoneStandard",
	"embeddings":"text-embedding-3-large@Standard","reranker":"Cohere-rerank-v4.0-fast@DataZoneStandard"}`

func TestCostSplitsCacheMeters(t *testing.T) {
	withPricingEnv(t, map[string]string{PricingDeploymentsEnv: prodDeployments})
	// 100K prompt tokens: 60K cache writes, 30K cache reads, 10K plain input;
	// 10K output. (10×2.20 + 30×0.22 + 60×2.75 + 10×13.20) / 1000 = 0.3256 USD.
	got, ok := Cost("llm-heavy", PricedUsage{InputTokens: 100_000, CachedTokens: 30_000, CacheWriteTokens: 60_000, OutputTokens: 10_000})
	if !ok || got != 325_600 {
		t.Fatalf("Cost = %d, %v; want 325600 micros", got, ok)
	}
}

func TestCostLongContextTier(t *testing.T) {
	withPricingEnv(t, map[string]string{PricingDeploymentsEnv: prodDeployments})
	got, _ := Cost("llm-light", PricedUsage{InputTokens: 300_000, OutputTokens: 1_000})
	want := int64(math.Round((300_000*0.44 + 1_000*1.98)))
	if got != want {
		t.Fatalf("long-context cost = %d, want %d", got, want)
	}
}

func TestCostRerankAndEmbeddings(t *testing.T) {
	withPricingEnv(t, map[string]string{PricingDeploymentsEnv: prodDeployments})
	if got, _ := Cost("reranker", PricedUsage{SearchUnits: 10}); got != 22_000 {
		t.Fatalf("rerank = %d, want 22000", got)
	}
	if got, _ := Cost("embeddings", PricedUsage{InputTokens: 1_000_000}); got != 158_000 {
		t.Fatalf("embeddings = %d, want 158000", got)
	}
}

// TestCHFMatchesInvoice reproduces billed CHF lines of the 2026-10-23..11-21
// invoice from usage quantities (cost / quantity, CHF per 1M tokens).
func TestCHFMatchesInvoice(t *testing.T) {
	withPricingEnv(t, map[string]string{PricingDeploymentsEnv: prodDeployments, CostCurrencyEnv: "CHF"})
	if CostCurrency() != "CHF" {
		t.Fatalf("currency = %s", CostCurrency())
	}
	cases := []struct {
		name   string
		dep    string
		usage  PricedUsage
		billed float64 // CHF
	}{
		{"terra DZ cache write", "llm-heavy", PricedUsage{InputTokens: 42_356, CacheWriteTokens: 42_356}, 0.0966950418},
		{"terra DZ output", "llm-heavy", PricedUsage{OutputTokens: 6_386}, 0.0699776603},
		{"luna DZ output", "llm-light", PricedUsage{OutputTokens: 14_723}, 0.0161334340},
		{"embeddings regional", "embeddings", PricedUsage{InputTokens: 3_827_040}, 0.5020055995},
		{"rerank DZ", "reranker", PricedUsage{SearchUnits: 1}, 0.00182633},
	}
	for _, c := range cases {
		got, ok := Cost(c.dep, c.usage)
		if !ok {
			t.Fatalf("%s: unpriced", c.name)
		}
		if rel := math.Abs(float64(got)/1e6-c.billed) / c.billed; rel > 0.002 {
			t.Errorf("%s: %.6f CHF, invoice %.6f CHF (%.2f%% off)", c.name, float64(got)/1e6, c.billed, rel*100)
		}
	}
}

func TestUnknownDeploymentUnpriced(t *testing.T) {
	withPricingEnv(t, nil)
	if _, ok := Cost("llm-heavy", PricedUsage{InputTokens: 10}); ok {
		t.Fatal("deployment without a mapping must be unpriced, not $0")
	}
	if _, ok := Cost("gpt-5.6-terra@GlobalStandard", PricedUsage{InputTokens: 10}); !ok {
		t.Fatal("a <model>@<SKU> deployment name prices directly")
	}
}

func TestOverridesAndUnknownCurrency(t *testing.T) {
	withPricingEnv(t, map[string]string{
		PricingOverridesEnv: `{"my-dev":{"input_per_m":1,"output_per_m":2}}`,
		CostCurrencyEnv:     "EUR", CostFXRateEnv: "0.5",
	})
	got, ok := Cost("my-dev", PricedUsage{InputTokens: 1_000_000, OutputTokens: 1_000_000})
	if !ok || got != 1_500_000 || CostCurrency() != "EUR" {
		t.Fatalf("override = %d %v %s", got, ok, CostCurrency())
	}
	withPricingEnv(t, map[string]string{CostCurrencyEnv: "JPY"})
	if CostCurrency() != "USD" {
		t.Fatal("a currency without a factor must fall back to USD, not mislabel USD amounts")
	}
}
