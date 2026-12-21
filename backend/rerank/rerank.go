package rerank

import (
	"context"
	"fmt"
	"net/http"
	"time"

	cohere "github.com/cohere-ai/cohere-go/v2"
	cohereclient "github.com/cohere-ai/cohere-go/v2/client"
	"github.com/cohere-ai/cohere-go/v2/option"

	"github.com/Jumpst3r/amberglow/backend/aiprovider"
	"github.com/Jumpst3r/amberglow/backend/aiusage"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/reqmetrics"
)

var (
	client      *cohereclient.Client
	model       string
	rerankURL   string
	providerTag string
	maxAttempts uint
)

// Init creates the Cohere-v2 client for the configured reranker (package
// aiprovider). Without one, Configured reports false and the pipeline keeps
// retrieval order.
func Init() {
	cfg, err := aiprovider.Load()
	if err != nil {
		logging.Fatalf("[rerank] %v", err)
	}
	r := cfg.Rerank
	if r == nil {
		client = nil
		logging.Infof("[rerank] no reranker configured (RERANK_URL unset); answers use retrieval order")
		return
	}
	model, providerTag, maxAttempts = r.Model, r.Name, r.MaxAttempts
	rerankURL = r.BaseURL + "/v2/rerank"

	// Record each round trip for the upstream-API metrics, then let the API's
	// own auth transport, if any, wrap it.
	transport := reqmetrics.Transport(r.Name, nil)
	if r.WrapTransport != nil {
		if transport, err = r.WrapTransport(transport); err != nil {
			logging.Fatalf("[rerank] %v", err)
		}
	}
	opts := []option.RequestOption{
		option.WithBaseURL(r.BaseURL),
		option.WithHTTPClient(&http.Client{Transport: transport}),
	}
	// A token-minting transport sets its own Authorization header per request;
	// WithToken would pin a static one over the top of it.
	if r.APIKey != "" {
		opts = append(opts, option.WithToken(r.APIKey))
	}
	client = cohereclient.NewClient(opts...)
	logging.Infof("[rerank] reranker initialized (endpoint=%s, model=%s, max_attempts=%d)", rerankURL, model, maxAttempts)
}

// Configured reports whether there is a reranker. Without one, retrieval
// order stands and relevance gates that read reranker scores do not apply.
func Configured() bool {
	if forced != nil {
		return *forced
	}
	return client != nil
}

var forced *bool

// SetConfiguredForTest makes Configured report v until the returned function
// runs. Tests only.
func SetConfiguredForTest(v bool) func() {
	prev := forced
	forced = &v
	return func() { forced = prev }
}

// callBudget bounds one Rerank call with all its retries. A rerank of a
// hundred passages takes well under a second; the rest is room for a retry
// or two after a brief throttle.
const callBudget = 8 * time.Second

// Model returns the configured reranker model name.
func Model() string { return model }

// Rerank sends documents to the Cohere reranker and returns the top-k indices
// with relevance scores, ordered by descending relevance.
func Rerank(ctx context.Context, query string, documents []string, topK int) ([]Result, *Meta, error) {
	if client == nil {
		return nil, nil, fmt.Errorf("rerank client not initialized")
	}

	release, err := aiusage.Hold(ctx, model, aiusage.PricedUsage{SearchUnits: searchUnitEstimate(query, documents)})
	if err != nil {
		return nil, nil, err
	}
	defer release()

	// Bound the call, retries included. A throttled reranker answers 429 and
	// the SDK backs off between attempts, which ran to 30 s and more under
	// load; every caller has a fallback (retrieval order), and a question is
	// better answered from it at once than after the wait.
	ctx, cancel := context.WithTimeout(ctx, callBudget)
	defer cancel()
	resp, err := client.V2.Rerank(ctx, &cohere.V2RerankRequest{
		Model:     model,
		Query:     query,
		Documents: documents,
		TopN:      cohere.Int(topK),
	}, option.WithMaxAttempts(maxAttempts))
	if err != nil {
		return nil, nil, fmt.Errorf("cohere rerank (endpoint=%s): %w", rerankURL, err)
	}

	results := make([]Result, 0, len(resp.Results))
	for _, r := range resp.Results {
		results = append(results, Result{
			Index:          r.Index,
			RelevanceScore: r.RelevanceScore,
		})
	}

	var meta Meta
	if m := resp.Meta; m != nil {
		if bu := m.BilledUnits; bu != nil {
			if bu.SearchUnits != nil {
				meta.SearchUnits = int(*bu.SearchUnits)
			}
		}
		if t := m.Tokens; t != nil {
			if t.InputTokens != nil {
				meta.InputTokens = int(*t.InputTokens)
			}
			if t.OutputTokens != nil {
				meta.OutputTokens = int(*t.OutputTokens)
			}
		}
	}

	aiusage.Record(ctx, usageEvent(meta, searchUnitEstimate(query, documents)))
	return results, &meta, nil
}

// usageEvent is the usage to record for a rerank whose response reported
// meta. A response that reports neither search units nor tokens is still
// billed: it is counted as the estimate the hold was made with, rather than
// as free.
func usageEvent(meta Meta, estimate int64) aiusage.Event {
	e := aiusage.Event{
		Provider: providerTag, Model: model,
		InputTokens: int64(meta.InputTokens), OutputTokens: int64(meta.OutputTokens),
		BilledUnits: int64(meta.SearchUnits), BillingUnit: "search_unit",
	}
	if meta.SearchUnits == 0 && meta.InputTokens == 0 && meta.OutputTokens == 0 {
		e.BilledUnits, e.Estimated = estimate, true
	}
	return e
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

// Meta holds token usage and billing info from the Cohere rerank response.
type Meta struct {
	InputTokens  int
	OutputTokens int
	SearchUnits  int
}
