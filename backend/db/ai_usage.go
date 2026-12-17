package db

import (
	"github.com/lib/pq"
)

// AIUsageEvent is one successful, provider-reported model invocation. The
// ledger is append-only: usage reporting and token quotas are computed from it,
// never reconstructed from conversations or optional tracing.
type AIUsageEvent struct {
	ChargedUserID       string
	Operation           string
	SubjectID           string
	Provider            string
	Model               string
	InputTokens         int64
	OutputTokens        int64
	TotalTokens         int64
	CachedTokens        int64
	CacheWriteTokens    int64
	BilledUnits         int64
	BillingUnit         string
	EstimatedCostMicros int64
	CostCurrency        string
	CostBasis           string
}

// Cost bases recorded in ai_usage_events.cost_basis.
const (
	CostBasisExact    = "exact"
	CostBasisBackfill = "backfill"
	CostBasisUnpriced = "unpriced"
	// CostBasisEstimate is usage the provider did not report (a stream
	// stopped before its usage chunk), estimated from the text sent and
	// received.
	CostBasisEstimate = "estimate"
)

// InsertAIUsageEvent persists a successful model response. It is best-effort:
// an unavailable database must not turn a completed model request into a
// user-facing failure.
func InsertAIUsageEvent(e AIUsageEvent) error {
	if DB == nil {
		return nil
	}
	_, err := DB.Exec(`
		INSERT INTO ai_usage_events (
			charged_user_id, operation, subject_id, provider, model,
			input_tokens, output_tokens, total_tokens, billed_units, billing_unit,
			estimated_cost_micros, cached_tokens, cache_write_tokens, cost_currency, cost_basis
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)
	`, e.ChargedUserID, e.Operation, e.SubjectID, e.Provider, e.Model,
		e.InputTokens, e.OutputTokens, e.TotalTokens, e.BilledUnits, e.BillingUnit,
		e.EstimatedCostMicros, e.CachedTokens, e.CacheWriteTokens, e.CostCurrency, e.CostBasis)
	return err
}

// UnpricedAIUsageEvent is a ledger row still waiting for a cost.
type UnpricedAIUsageEvent struct {
	ID               int64
	Model            string
	InputTokens      int64
	OutputTokens     int64
	CachedTokens     int64
	CacheWriteTokens int64
	BilledUnits      int64
	BillingUnit      string
	CostBasis        string
}

// ListUnpricedAIUsageEvents returns up to limit rows with no cost yet (never
// priced, or recorded before their model had rates), oldest id after afterID.
func ListUnpricedAIUsageEvents(afterID int64, limit int) ([]UnpricedAIUsageEvent, error) {
	rows, err := DB.Query(`
		SELECT id, model, input_tokens, output_tokens, cached_tokens, cache_write_tokens,
			billed_units, billing_unit, cost_basis
		FROM ai_usage_events
		WHERE cost_basis IN ('', 'unpriced') AND id > $1
		ORDER BY id LIMIT $2
	`, afterID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []UnpricedAIUsageEvent
	for rows.Next() {
		var e UnpricedAIUsageEvent
		if err := rows.Scan(&e.ID, &e.Model, &e.InputTokens, &e.OutputTokens, &e.CachedTokens,
			&e.CacheWriteTokens, &e.BilledUnits, &e.BillingUnit, &e.CostBasis); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// SetAIUsageEventCosts writes computed costs. Only rows still unpriced are
// touched, so a concurrent writer or a second replica cannot clobber a cost.
func SetAIUsageEventCosts(ids, micros []int64, bases []string, currency string) error {
	if len(ids) == 0 {
		return nil
	}
	_, err := DB.Exec(`
		UPDATE ai_usage_events e
		SET estimated_cost_micros = v.cost, cost_basis = v.basis, cost_currency = $4
		FROM unnest($1::bigint[], $2::bigint[], $3::text[]) AS v(id, cost, basis)
		WHERE e.id = v.id AND e.cost_basis IN ('', 'unpriced')
	`, pq.Array(ids), pq.Array(micros), pq.Array(bases), currency)
	return err
}
