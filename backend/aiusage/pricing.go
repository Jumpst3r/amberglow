package aiusage

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"strconv"
	"strings"
	"sync"

	"github.com/Jumpst3r/amberglow/backend/logging"
)

// Rates is one priced model in US dollars, as Azure lists it: per million
// tokens for chat and embedding models, per thousand search units for
// rerankers. Cached input and cache writes are separate meters on GPT-5.6:
// a cache read is billed at a tenth of input, a cache write at 1.25×.
type Rates struct {
	InputPerM       float64 `json:"input_per_m"`
	CachedInputPerM float64 `json:"cached_input_per_m"`
	CacheWritePerM  float64 `json:"cache_write_per_m"`
	OutputPerM      float64 `json:"output_per_m"`
	// Long-context rates apply to the whole request when its prompt exceeds
	// LongContextTokens. Zero LongContextTokens means a single tier.
	LongContextTokens   int64   `json:"long_context_tokens,omitempty"`
	LongInputPerM       float64 `json:"long_input_per_m,omitempty"`
	LongCachedInputPerM float64 `json:"long_cached_input_per_m,omitempty"`
	LongCacheWritePerM  float64 `json:"long_cache_write_per_m,omitempty"`
	LongOutputPerM      float64 `json:"long_output_per_m,omitempty"`
	SearchUnitPer1K     float64 `json:"search_unit_per_1k,omitempty"`
}

// gpt56LongContextTokens is where the GPT-5.6 "LongCo" meters start. Azure
// does not publish the GPT-5.6 threshold; 272K is the boundary it documents
// for GPT-5.4, and no request here comes near it (the November 2026 bill has
// no long-context usage at all). Override per model with AI_PRICING_JSON.
const gpt56LongContextTokens = 272_000

func gpt56(in, cachedIn, cacheWrite, out, longIn, longCachedIn, longCacheWrite, longOut float64) Rates {
	return Rates{
		InputPerM: in, CachedInputPerM: cachedIn, CacheWritePerM: cacheWrite, OutputPerM: out,
		LongContextTokens: gpt56LongContextTokens,
		LongInputPerM:     longIn, LongCachedInputPerM: longCachedIn, LongCacheWritePerM: longCacheWrite, LongOutputPerM: longOut,
	}
}

// defaultRates are Azure retail list prices for Sweden Central (USD), read
// from the Azure Retail Prices API on 2026-11-22 (meters effective
// 2026-08-01) and checked against the subscription's actual invoice for
// 2026-10-23..2026-11-21: every meter billed within 0.1% of list. Keys are
// "<model>@<deployment SKU>", the way Terraform names them.
var defaultRates = map[string]Rates{
	"gpt-5.6-luna@DataZoneStandard":         gpt56(0.22, 0.022, 0.275, 1.32, 0.44, 0.044, 0.55, 1.98),
	"gpt-5.6-luna@GlobalStandard":           gpt56(0.20, 0.020, 0.25, 1.20, 0.40, 0.040, 0.50, 1.80),
	"gpt-5.6-terra@DataZoneStandard":        gpt56(2.20, 0.22, 2.75, 13.20, 4.40, 0.44, 5.50, 19.80),
	"gpt-5.6-terra@GlobalStandard":          gpt56(2.00, 0.20, 2.50, 12.00, 4.00, 0.40, 5.00, 18.00),
	"gpt-5.6-sol@DataZoneStandard":          gpt56(4.40, 0.44, 5.50, 22.00, 8.80, 0.88, 11.00, 33.00),
	"gpt-5.6-sol@GlobalStandard":            gpt56(4.00, 0.40, 5.00, 20.00, 8.00, 0.80, 10.00, 30.00),
	"text-embedding-3-large@Standard":       {InputPerM: 0.158},
	"text-embedding-3-large@GlobalStandard": {InputPerM: 0.13},
	// No Data Zone embedding meter is listed yet (2026-12-01). Every model
	// with both lists Data Zone at 1.1 × Global, so 0.13 × 1.1. Both
	// embeddings deployments (prod and staging) run on Data Zone.
	"text-embedding-3-large@DataZoneStandard":  {InputPerM: 0.143},
	"text-embedding-3-small@Standard":          {InputPerM: 0.025},
	"text-embedding-3-small@GlobalStandard":    {InputPerM: 0.02},
	"Cohere-rerank-v4.0-fast@DataZoneStandard": {SearchUnitPer1K: 2.20},
	"Cohere-rerank-v4.0-fast@GlobalStandard":   {SearchUnitPer1K: 2.00},
	"Cohere-rerank-v4.0-pro@DataZoneStandard":  {SearchUnitPer1K: 2.75},
	"Cohere-rerank-v4.0-pro@GlobalStandard":    {SearchUnitPer1K: 2.50},
}

// usdTo converts list prices into the invoice currency. Azure prices
// non-USD currencies at a fixed factor of the USD list, not a live FX
// rate: CHF list prices on 2026-11-22 were exactly 0.83015 × USD, which
// also reproduces the invoiced embedding rate. Override with AI_COST_FX_RATE.
var usdTo = map[string]float64{
	"USD": 1,
	"CHF": 0.83015,
}

// Pricing environment:
//
//   - AI_PRICING_DEPLOYMENTS maps deployment names to "<model>@<SKU>", e.g.
//     {"llm-heavy":"gpt-5.6-terra@DataZoneStandard"}. Terraform writes it from
//     the deployment resources, so a model swap reprices automatically.
//   - AI_PRICING_JSON adds or overrides Rates (USD), keyed by deployment name
//     or by "<model>@<SKU>".
//   - AI_COST_CURRENCY is the invoice currency costs are stored in (default
//     USD); AI_COST_FX_RATE overrides its factor from USD.
const (
	PricingDeploymentsEnv = "AI_PRICING_DEPLOYMENTS"
	PricingOverridesEnv   = "AI_PRICING_JSON"
	CostCurrencyEnv       = "AI_COST_CURRENCY"
	CostFXRateEnv         = "AI_COST_FX_RATE"
)

type pricing struct {
	deployments map[string]string
	overrides   map[string]Rates
	currency    string
	fx          float64
}

var (
	pricingOnce sync.Once
	pricingCfg  pricing
)

func loadPricing() pricing {
	p := pricing{deployments: map[string]string{}, overrides: map[string]Rates{}, currency: "USD", fx: 1}
	if v := strings.TrimSpace(os.Getenv(PricingDeploymentsEnv)); v != "" {
		if err := json.Unmarshal([]byte(v), &p.deployments); err != nil {
			logging.Ctx(context.Background()).Errorf("ai pricing: %s is not a JSON object of strings: %v", PricingDeploymentsEnv, err)
		}
	}
	if v := strings.TrimSpace(os.Getenv(PricingOverridesEnv)); v != "" {
		if err := json.Unmarshal([]byte(v), &p.overrides); err != nil {
			logging.Ctx(context.Background()).Errorf("ai pricing: %s is not a JSON object of rates: %v", PricingOverridesEnv, err)
		}
	}
	if c := strings.ToUpper(strings.TrimSpace(os.Getenv(CostCurrencyEnv))); c != "" {
		p.currency = c
		f, ok := usdTo[c]
		if !ok {
			f = 0
		}
		p.fx = f
	}
	if v, err := strconv.ParseFloat(strings.TrimSpace(os.Getenv(CostFXRateEnv)), 64); err == nil && v > 0 {
		p.fx = v
	}
	if p.fx <= 0 {
		logging.Ctx(context.Background()).Errorf("ai pricing: no USD conversion for %s; set %s. Costs are stored in USD.", p.currency, CostFXRateEnv)
		p.currency, p.fx = "USD", 1
	}
	return p
}

func cfg() pricing {
	pricingOnce.Do(func() { pricingCfg = loadPricing() })
	return pricingCfg
}

// resetPricingForTest re-reads the environment on the next lookup.
func resetPricingForTest() { pricingOnce = sync.Once{} }

// CostCurrency is the ISO code stored costs are expressed in.
func CostCurrency() string { return cfg().currency }

// RatesFor resolves a deployment (the ledger's model column) to its rates.
func RatesFor(deployment string) (Rates, bool) {
	p := cfg()
	if r, ok := p.overrides[deployment]; ok {
		return r, true
	}
	key := p.deployments[deployment]
	if key == "" {
		// Deployments named "<model>@<SKU>" or configured that way directly.
		key = deployment
	}
	if r, ok := p.overrides[key]; ok {
		return r, true
	}
	r, ok := defaultRates[key]
	return r, ok
}

// PricedUsage is the billable breakdown of one call. CachedTokens and
// CacheWriteTokens are subsets of InputTokens, as Azure reports them: the
// November 2026 invoice's three input meters sum to the prompt tokens Azure
// Monitor counts for the same deployments.
type PricedUsage struct {
	InputTokens      int64
	CachedTokens     int64
	CacheWriteTokens int64
	OutputTokens     int64
	SearchUnits      int64
}

// Cost prices one call in the configured currency's micro-units. ok is false
// when the deployment has no known rates.
func Cost(deployment string, u PricedUsage) (micros int64, ok bool) {
	r, ok := RatesFor(deployment)
	if !ok {
		return 0, false
	}
	in, cached, write, out := r.InputPerM, r.CachedInputPerM, r.CacheWritePerM, r.OutputPerM
	if r.LongContextTokens > 0 && u.InputTokens > r.LongContextTokens {
		in, cached, write, out = r.LongInputPerM, r.LongCachedInputPerM, r.LongCacheWritePerM, r.LongOutputPerM
	}
	cachedTok, writeTok := u.CachedTokens, u.CacheWriteTokens
	if cachedTok+writeTok > u.InputTokens {
		// Defensive: never bill negative uncached input.
		writeTok = max(0, u.InputTokens-cachedTok)
		cachedTok = min(cachedTok, u.InputTokens)
	}
	uncached := u.InputTokens - cachedTok - writeTok
	usd := (float64(uncached)*in + float64(cachedTok)*cached + float64(writeTok)*write + float64(u.OutputTokens)*out) / 1e6
	usd += float64(u.SearchUnits) * r.SearchUnitPer1K / 1e3
	return int64(math.Round(usd * cfg().fx * 1e6)), true
}
