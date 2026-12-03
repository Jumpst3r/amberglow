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

// testRates are synthetic rates in the shape a provider's price list has: a
// chat model with cache meters and a long-context tier, an embedding model and
// a reranker.
var testRates = map[string]Rates{
	"chat-large@Standard": {
		InputPerM: 2.20, CachedInputPerM: 0.22, CacheWritePerM: 2.75, OutputPerM: 13.20,
		LongContextTokens: 272_000, LongInputPerM: 4.40, LongCachedInputPerM: 0.44, LongCacheWritePerM: 5.50, LongOutputPerM: 19.80,
	},
	"chat-small@Standard": {
		InputPerM: 0.22, CachedInputPerM: 0.022, CacheWritePerM: 0.275, OutputPerM: 1.32,
		LongContextTokens: 272_000, LongInputPerM: 0.44, LongCachedInputPerM: 0.044, LongCacheWritePerM: 0.55, LongOutputPerM: 1.98,
	},
	"embed@Standard":  {InputPerM: 0.158},
	"rerank@Standard": {SearchUnitPer1K: 2.20},
}

const testDeployments = `{"llm-heavy":"chat-large@Standard","llm-light":"chat-small@Standard",
	"embeddings":"embed@Standard","reranker":"rerank@Standard"}`

// withTestRates installs testRates as the default rates for one test.
func withTestRates(t *testing.T) {
	t.Helper()
	saved := DefaultRates
	DefaultRates = testRates
	t.Cleanup(func() { DefaultRates = saved })
}

func TestCostSplitsCacheMeters(t *testing.T) {
	withTestRates(t)
	withPricingEnv(t, map[string]string{PricingDeploymentsEnv: testDeployments})
	// 100K prompt tokens: 60K cache writes, 30K cache reads, 10K plain input;
	// 10K output. (10×2.20 + 30×0.22 + 60×2.75 + 10×13.20) / 1000 = 0.3256 USD.
	got, ok := Cost("llm-heavy", PricedUsage{InputTokens: 100_000, CachedTokens: 30_000, CacheWriteTokens: 60_000, OutputTokens: 10_000})
	if !ok || got != 325_600 {
		t.Fatalf("Cost = %d, %v; want 325600 micros", got, ok)
	}
}

func TestCostLongContextTier(t *testing.T) {
	withTestRates(t)
	withPricingEnv(t, map[string]string{PricingDeploymentsEnv: testDeployments})
	got, _ := Cost("llm-light", PricedUsage{InputTokens: 300_000, OutputTokens: 1_000})
	want := int64(math.Round((300_000*0.44 + 1_000*1.98)))
	if got != want {
		t.Fatalf("long-context cost = %d, want %d", got, want)
	}
}

func TestCostRerankAndEmbeddings(t *testing.T) {
	withTestRates(t)
	withPricingEnv(t, map[string]string{PricingDeploymentsEnv: testDeployments})
	if got, _ := Cost("reranker", PricedUsage{SearchUnits: 10}); got != 22_000 {
		t.Fatalf("rerank = %d, want 22000", got)
	}
	if got, _ := Cost("embeddings", PricedUsage{InputTokens: 1_000_000}); got != 158_000 {
		t.Fatalf("embeddings = %d, want 158000", got)
	}
}

func TestCoreShipsNoRates(t *testing.T) {
	withPricingEnv(t, nil)
	if _, ok := Cost("chat-large@Standard", PricedUsage{InputTokens: 10}); ok {
		t.Fatal("the core prices nothing without AI_PRICING_JSON or a deployment's rates")
	}
}

func TestUnknownDeploymentUnpriced(t *testing.T) {
	withTestRates(t)
	withPricingEnv(t, nil)
	if _, ok := Cost("llm-heavy", PricedUsage{InputTokens: 10}); ok {
		t.Fatal("deployment without a mapping must be unpriced, not $0")
	}
	if _, ok := Cost("chat-large@Standard", PricedUsage{InputTokens: 10}); !ok {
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
