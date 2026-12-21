// Package aiusage carries attribution through request and worker contexts and
// persists provider-reported usage in the database ledger.
package aiusage

import (
	"context"
	"sync"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
)

type attributionKey struct{}

type Attribution struct {
	ChargedUserID string
	Operation     string
	SubjectID     string
}

// WithAttribution marks downstream model calls as chargeable to one user. It
// is deliberately independent of HTTP/Gin so background workers use it too.
func WithAttribution(ctx context.Context, chargedUserID, operation, subjectID string) context.Context {
	return context.WithValue(ctx, attributionKey{}, Attribution{
		ChargedUserID: chargedUserID,
		Operation:     operation,
		SubjectID:     subjectID,
	})
}

// unattributedOperation marks a call whose context carries no attribution.
const unattributedOperation = "unattributed"

func attributionFrom(ctx context.Context) Attribution {
	if a, ok := ctx.Value(attributionKey{}).(Attribution); ok {
		return a
	}
	return Attribution{ChargedUserID: "system", Operation: unattributedOperation}
}

type Event struct {
	Provider     string
	Model        string
	InputTokens  int64
	OutputTokens int64
	TotalTokens  int64
	// CachedTokens (cache reads) and CacheWriteTokens are the parts of
	// InputTokens billed at the cache meters rather than plain input.
	CachedTokens     int64
	CacheWriteTokens int64
	BilledUnits      int64
	BillingUnit      string
	// Estimated marks usage the provider never reported (a stream stopped
	// before its usage chunk), counted from what was sent and received.
	Estimated bool
}

// Record stores one successful provider response. Observation must never
// interfere with serving a result, so insertion errors are logged and ignored.
func Record(ctx context.Context, e Event) {
	a := attributionFrom(ctx)
	if e.TotalTokens == 0 {
		e.TotalTokens = e.InputTokens + e.OutputTokens
	}
	if e.TotalTokens == 0 && e.BilledUnits == 0 {
		return
	}
	pu := PricedUsage{InputTokens: e.InputTokens, CachedTokens: e.CachedTokens, CacheWriteTokens: e.CacheWriteTokens, OutputTokens: e.OutputTokens}
	if e.BillingUnit == "search_unit" {
		pu.SearchUnits = e.BilledUnits
	}
	cost, priced := Cost(e.Model, pu)
	basis := db.CostBasisExact
	switch {
	case !priced:
		basis = db.CostBasisUnpriced
	case e.Estimated:
		basis = db.CostBasisEstimate
	}
	if t, ok := ctx.Value(tallyKey{}).(*Tally); ok {
		t.add(e, cost)
	}
	if err := db.InsertAIUsageEvent(db.AIUsageEvent{
		ChargedUserID: a.ChargedUserID, Operation: a.Operation, SubjectID: a.SubjectID,
		Provider: e.Provider, Model: e.Model, InputTokens: e.InputTokens,
		OutputTokens: e.OutputTokens, TotalTokens: e.TotalTokens,
		CachedTokens: e.CachedTokens, CacheWriteTokens: e.CacheWriteTokens,
		BilledUnits: e.BilledUnits, BillingUnit: e.BillingUnit,
		EstimatedCostMicros: cost, CostCurrency: CostCurrency(), CostBasis: basis,
	}); err != nil {
		logging.Ctx(ctx).Errorf("ai usage: record %s/%s: %v", e.Provider, e.Model, err)
	}
}

type tallyKey struct{}

// Tally sums the usage of every model call made under one context, so a
// request can report what it cost (the answer's "stats for nerds") without
// reading the ledger back. Safe for concurrent use.
type Tally struct {
	mu           sync.Mutex
	calls        int
	inputTokens  int64
	outputTokens int64
	cachedTokens int64
	cacheWrites  int64
	billedUnits  int64
	costMicros   int64
}

// TallySnapshot is a point-in-time copy of a Tally.
type TallySnapshot struct {
	Calls        int   `json:"calls"`
	InputTokens  int64 `json:"input_tokens"`
	OutputTokens int64 `json:"output_tokens"`
	// CachedTokens and CacheWriteTokens are the parts of InputTokens served
	// from, or written to, the provider's prompt cache.
	CachedTokens     int64 `json:"cached_tokens,omitempty"`
	CacheWriteTokens int64 `json:"cache_write_tokens,omitempty"`
	// BilledUnits counts non-token billing (e.g. rerank search units).
	BilledUnits int64 `json:"billed_units,omitempty"`
	// CostMicros is the estimated cost in Currency micro-units.
	CostMicros int64  `json:"cost_micros,omitempty"`
	Currency   string `json:"currency,omitempty"`
}

// WithTally returns ctx carrying a fresh Tally that Record adds to.
func WithTally(ctx context.Context) (context.Context, *Tally) {
	t := &Tally{}
	return context.WithValue(ctx, tallyKey{}, t), t
}

func (t *Tally) add(e Event, costMicros int64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.calls++
	t.inputTokens += e.InputTokens
	t.outputTokens += e.OutputTokens
	t.cachedTokens += e.CachedTokens
	t.cacheWrites += e.CacheWriteTokens
	t.billedUnits += e.BilledUnits
	t.costMicros += costMicros
}

// Snapshot returns the totals so far.
func (t *Tally) Snapshot() TallySnapshot {
	if t == nil {
		return TallySnapshot{}
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return TallySnapshot{
		Calls: t.calls, InputTokens: t.inputTokens, OutputTokens: t.outputTokens,
		CachedTokens: t.cachedTokens, CacheWriteTokens: t.cacheWrites,
		BilledUnits: t.billedUnits, CostMicros: t.costMicros, Currency: CostCurrency(),
	}
}
