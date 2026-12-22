package rerank

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Jumpst3r/amberglow/backend/aiprovider"
	"github.com/Jumpst3r/amberglow/backend/aiusage"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/reqmetrics"
)

// api is the configured reranker, nil without one.
var api *caller

// HedgeEnv names the hedge delay in milliseconds (see caller.hedgeDelay);
// 0 turns hedging off.
const HedgeEnv = "RERANK_HEDGE_MS"

// defaultHedgeDelay is well past the slowest rerank seen in normal running
// (p99 under 800 ms), so a hedge goes out only for a request that has
// stalled.
const defaultHedgeDelay = 1500 * time.Millisecond

// Init sets up the configured reranker (package aiprovider). Without one,
// Configured reports false and the pipeline keeps retrieval order.
func Init() {
	cfg, err := aiprovider.Load()
	if err != nil {
		logging.Fatalf("[rerank] %v", err)
	}
	r := cfg.Rerank
	if r == nil {
		api = nil
		logging.Infof("[rerank] no reranker configured (RERANK_URL unset); answers use retrieval order")
		return
	}
	hedge, err := hedgeDelayFromEnv()
	if err != nil {
		logging.Fatalf("[rerank] %v", err)
	}

	// Record each round trip for the upstream-API metrics, then let the API's
	// own auth transport, if any, wrap it.
	transport := reqmetrics.Transport(r.Name, nil)
	if r.WrapTransport != nil {
		if transport, err = r.WrapTransport(transport); err != nil {
			logging.Fatalf("[rerank] %v", err)
		}
	}
	api = newCaller(&http.Client{Transport: transport}, r.BaseURL+"/v2/rerank", r.APIKey, r.Model, r.Name)
	api.hedgeDelay = hedge
	// MaxAttempts bounds the requests made one after another: 1 makes none
	// after a failure. A call retries at most once (see caller.retryWait).
	api.retry = r.MaxAttempts > 1
	logging.Infof("[rerank] reranker initialized (endpoint=%s, model=%s, hedge=%s, retry=%t)", api.url, api.model, hedge, api.retry)
}

// hedgeDelayFromEnv reads HedgeEnv: defaultHedgeDelay when unset, 0 (off)
// or a positive number of milliseconds otherwise.
func hedgeDelayFromEnv() (time.Duration, error) {
	v := strings.TrimSpace(os.Getenv(HedgeEnv))
	if v == "" {
		return defaultHedgeDelay, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("%s=%q: want a number of milliseconds, 0 for no hedge", HedgeEnv, v)
	}
	return time.Duration(n) * time.Millisecond, nil
}

// Configured reports whether there is a reranker. Without one, retrieval
// order stands and relevance gates that read reranker scores do not apply.
func Configured() bool {
	if forced != nil {
		return *forced
	}
	return api != nil
}

var forced *bool

// SetConfiguredForTest makes Configured report v until the returned function
// runs. Tests only.
func SetConfiguredForTest(v bool) func() {
	prev := forced
	forced = &v
	return func() { forced = prev }
}

// callBudget bounds one Rerank call, hedge and retry included. A rerank of a
// hundred passages takes well under a second; the rest is room for a hedge
// or a retry. Every caller has a fallback (retrieval order), and a question
// is better answered from it at once than after a long wait.
const callBudget = 8 * time.Second

// Model returns the configured reranker model name.
func Model() string {
	if api == nil {
		return ""
	}
	return api.model
}

// Rerank sends documents to the reranker and returns the top-k indices with
// relevance scores, ordered by descending relevance. See caller.rerank for
// how a stalled or failed request is hedged and retried.
func Rerank(ctx context.Context, query string, documents []string, topK int) ([]Result, *Meta, error) {
	if api == nil {
		return nil, nil, fmt.Errorf("rerank client not initialized")
	}
	return api.rerank(ctx, query, documents, topK)
}

// usageEvent is the usage to record for a rerank whose response reported
// meta. A response that reports neither search units nor tokens is still
// billed: it is counted as the estimate the hold was made with, rather than
// as free.
func (c *caller) usageEvent(meta Meta, estimate int64) aiusage.Event {
	e := aiusage.Event{
		Provider: c.provider, Model: c.model,
		InputTokens: int64(meta.InputTokens), OutputTokens: int64(meta.OutputTokens),
		BilledUnits: int64(meta.SearchUnits), BillingUnit: "search_unit",
	}
	if meta.SearchUnits == 0 && meta.InputTokens == 0 && meta.OutputTokens == 0 {
		e.BilledUnits, e.Estimated = estimate, true
	}
	return e
}

// lostEvent is the usage to record for a request the reranker received
// whose response never arrived whole: cancelled once another attempt had
// answered, cut off at the deadline, or unreadable. The provider may bill it
// all the same, so it is charged the estimate its hold was made with, as
// lost chat completions are (llm.recordLostCall), rather than as free.
func (c *caller) lostEvent(estimate int64) aiusage.Event {
	return aiusage.Event{
		Provider: c.provider, Model: c.model,
		BilledUnits: estimate, BillingUnit: "search_unit", Estimated: true,
	}
}

// searchUnitEstimate bounds the search units a rerank bills: one per hundred
// documents, a document counting once for each 500 tokens it and the query
// run to. Rerankers bill long documents as several, in chunks of 500 tokens
// or more, so this errs high.
func searchUnitEstimate(query string, documents []string) int64 {
	var chunks int64
	for _, d := range documents {
		chunks += (aiusage.EstimateTokens(len(query)+len(d)) + 499) / 500
	}
	return max(1, (chunks+99)/100)
}

// Result holds the index into the original documents slice and its relevance score.
type Result struct {
	Index          int
	RelevanceScore float64
}

// Meta holds token usage and billing info from the rerank response.
type Meta struct {
	InputTokens  int
	OutputTokens int
	SearchUnits  int
}
