package rerank

import "testing"

// A rerank whose response reports no usage is recorded as the hold's
// estimate, not dropped as free; reported usage is recorded as it is.
func TestUsageEventEstimatesUnreportedUsage(t *testing.T) {
	c := newCaller(nil, "", "", "rerank-test", "test")
	e := c.usageEvent(Meta{}, 3)
	if e.BilledUnits != 3 || !e.Estimated || e.BillingUnit != "search_unit" {
		t.Errorf("no usage reported: %+v; want 3 estimated search units", e)
	}
	e = c.usageEvent(Meta{SearchUnits: 1}, 3)
	if e.BilledUnits != 1 || e.Estimated {
		t.Errorf("one search unit reported: %+v", e)
	}
	e = c.usageEvent(Meta{InputTokens: 900}, 3)
	if e.BilledUnits != 0 || e.Estimated || e.InputTokens != 900 {
		t.Errorf("tokens reported: %+v", e)
	}
}
