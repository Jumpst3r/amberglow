package aiusage

import (
	"context"
	"time"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
)

// BackfillCosts prices ledger rows that have no cost yet: rows recorded
// without pricing, and rows whose model had no rates at the time. Rows
// without a cache-token breakdown are priced with all input at the plain
// input rate and marked 'backfill', which can read low where cache writes
// cost more than input. Safe to run concurrently.
//
// unpriced counts rows newly found to have no rates.
func BackfillCosts(ctx context.Context) (priced, unpriced int, err error) {
	currency := CostCurrency()
	var after int64
	for {
		if err := ctx.Err(); err != nil {
			return priced, unpriced, err
		}
		batch, err := db.ListUnpricedAIUsageEvents(after, 2000)
		if err != nil || len(batch) == 0 {
			return priced, unpriced, err
		}
		ids := make([]int64, 0, len(batch))
		costs := make([]int64, 0, len(batch))
		bases := make([]string, 0, len(batch))
		for _, e := range batch {
			after = e.ID
			pu := PricedUsage{InputTokens: e.InputTokens, CachedTokens: e.CachedTokens, CacheWriteTokens: e.CacheWriteTokens, OutputTokens: e.OutputTokens}
			if e.BillingUnit == "search_unit" {
				pu.SearchUnits = e.BilledUnits
			}
			cost, ok := Cost(e.Model, pu)
			basis := db.CostBasisBackfill
			switch {
			case !ok:
				if e.CostBasis == db.CostBasisUnpriced {
					continue
				}
				unpriced++
				basis = db.CostBasisUnpriced
			case e.CostBasis == db.CostBasisUnpriced:
				// Recorded with the full breakdown, just no rates then.
				basis = db.CostBasisExact
				priced++
			default:
				priced++
			}
			ids = append(ids, e.ID)
			costs = append(costs, cost)
			bases = append(bases, basis)
		}
		if err := db.SetAIUsageEventCosts(ids, costs, bases, currency); err != nil {
			return priced, unpriced, err
		}
	}
}

// StartCostBackfill runs BackfillCosts shortly after startup and then hourly,
// so rows for a model that gains rates later are priced without a restart.
func StartCostBackfill(stop <-chan struct{}) {
	logging.GoForever("aiusage.costBackfill", func() {
		t := time.NewTimer(30 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
			priced, unpriced, err := BackfillCosts(ctx)
			cancel()
			if err != nil {
				logging.Errorf("ai usage cost backfill: %v", err)
			} else if priced > 0 || unpriced > 0 {
				logging.Infof("ai usage cost backfill: priced %d rows, %d more rows have no rates", priced, unpriced)
			}
			t.Reset(time.Hour)
		}
	})
}
