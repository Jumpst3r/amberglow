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

// Rates is one priced model in US dollars: per million tokens for chat and
// embedding models, per thousand search units for rerankers. Cached input
// (cache reads) and cache writes are separate meters where the provider
// bills them.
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

// DefaultRates are the built-in rates (USD), keyed by "<model>@<SKU>" or by
// deployment name. The core ships none: set AI_PRICING_JSON, or let a
// deployment fill this from an init() of its own (see package ext).
var DefaultRates = map[string]Rates{}

// USDFactors convert USD list prices into a billing currency, for providers
// that price other currencies at a fixed factor of the USD list rather than a
// live exchange rate. AI_COST_FX_RATE overrides the factor.
var USDFactors = map[string]float64{"USD": 1}

// Pricing environment:
//
//   - AI_PRICING_DEPLOYMENTS maps deployment names to "<model>@<SKU>", e.g.
//     {"llm-heavy":"some-model@Standard"}.
//   - AI_PRICING_JSON adds or overrides Rates (USD), keyed by deployment name
//     or by "<model>@<SKU>".
//   - AI_COST_CURRENCY is the billing currency costs are stored in (default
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
		f, ok := USDFactors[c]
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

// ResetPricingForTest is resetPricingForTest for other packages' tests.
func ResetPricingForTest() { resetPricingForTest() }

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
	r, ok := DefaultRates[key]
	return r, ok
}

// PricedUsage is the billable breakdown of one call. CachedTokens and
// CacheWriteTokens are subsets of InputTokens, as the API reports them.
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
