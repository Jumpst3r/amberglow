package rerank

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	cohere "github.com/cohere-ai/cohere-go/v2"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/Jumpst3r/amberglow/backend/aiprovider"
	"github.com/Jumpst3r/amberglow/backend/aiusage"
	"github.com/Jumpst3r/amberglow/backend/logging"
)

// The attempts a call can make: the first request, one hedge sent beside a
// request that has not answered after the hedge delay, and one retry after a
// request failed.
const (
	attemptFirst = "first"
	attemptHedge = "hedge"
	attemptRetry = "retry"
	maxAttempts  = 3
)

const (
	// minRetryBudget is the time a retry needs left before the deadline to be
	// worth sending: a rerank answers in well under a second.
	minRetryBudget = time.Second
	// defaultRetryAfter is the wait after a 429 that names none.
	defaultRetryAfter = time.Second
	// maxResponseBytes bounds a response body; a rerank's is a few kilobytes.
	maxResponseBytes = 16 << 20
)

// caller makes rerank requests to one Cohere-v2-compatible endpoint.
type caller struct {
	http     *http.Client
	url      string
	apiKey   string
	model    string
	provider string
	// budget bounds a whole call, every attempt included.
	budget time.Duration
	// hedgeDelay is how long a lone request may go unanswered before an
	// identical second one is sent beside it; 0 sends none.
	hedgeDelay time.Duration
	// retry allows one more request after a failed one (see retryWait).
	retry bool

	// hold and record are aiusage.Hold and aiusage.Record; tests replace them.
	hold   func(context.Context, string, aiusage.PricedUsage) (func(), error)
	record func(context.Context, aiusage.Event)
	// running counts attempts whose goroutine has not finished (recorded its
	// usage and released its hold), which can outlast the call that started
	// them by the moment a cancelled request takes to stop. Tests wait on it.
	running sync.WaitGroup
}

func newCaller(client *http.Client, url, apiKey, model, provider string) *caller {
	return &caller{
		http: client, url: url, apiKey: apiKey, model: model, provider: provider,
		budget: callBudget, hedgeDelay: defaultHedgeDelay, retry: true,
		hold: aiusage.Hold, record: aiusage.Record,
	}
}

// outcome is how one attempt ended.
type outcome struct {
	kind    string
	results []Result
	meta    Meta
	err     error
	// status is the HTTP status of a request the reranker refused, else 0.
	status int
	// retryAfter is the wait a 429 asked for, 0 when it named none.
	retryAfter time.Duration
	latency    time.Duration
}

// rerank makes one rerank call within c.budget, and copes with the
// reranker's rare stalls and failures without waiting the budget out:
//
//   - A request still unanswered after c.hedgeDelay gets one identical
//     request sent beside it. The first to answer wins and the other is
//     cancelled. A call hedges once at most.
//   - After a failed request, with nothing else in flight, the call retries
//     once: at once after a 5xx or a broken connection, after the wait a 429
//     names (Retry-After), and not at all after another 4xx or a timeout.
//     A retry is sent only when the deadline leaves room for it.
//
// Every request holds the most it can cost against the charged account
// before it goes out (aiusage.Hold), and records what it used: what its
// response reports, or, for a request that went out and whose response was
// lost (the hedge's loser among them), the estimate the hold was made with.
// A request refused with a status records nothing: it is not billed.
//
// The rag.rerank span in ctx gets the attempts made, whether the call
// hedged, and which attempt answered and how fast.
func (c *caller) rerank(ctx context.Context, query string, documents []string, topK int) ([]Result, *Meta, error) {
	body, err := json.Marshal(&cohere.V2RerankRequest{
		Model:     c.model,
		Query:     query,
		Documents: documents,
		TopN:      cohere.Int(topK),
	})
	if err != nil {
		return nil, nil, fmt.Errorf("rerank request: %w", err)
	}
	estimate := searchUnitEstimate(query, documents)
	span := trace.SpanFromContext(ctx)

	// Returning cancels whatever attempt is still in flight.
	ctx, cancel := context.WithTimeout(ctx, c.budget)
	defer cancel()
	deadline, _ := ctx.Deadline()

	out := make(chan outcome, maxAttempts) // never blocks an attempt
	attempts, inflight := 0, 0
	hedged, retried := false, false
	start := func(kind string) error {
		release, err := c.hold(ctx, c.model, aiusage.PricedUsage{SearchUnits: estimate})
		if err != nil {
			return err
		}
		attempts++
		inflight++
		c.running.Add(1)
		go c.attempt(ctx, kind, body, estimate, release, out)
		return nil
	}
	done := func() {
		span.SetAttributes(
			attribute.Bool("rag.rerank.hedged", hedged),
			attribute.Int("rag.rerank.attempts", attempts),
		)
	}
	fail := func(err error) ([]Result, *Meta, error) {
		done()
		return nil, nil, fmt.Errorf("rerank (endpoint=%s): %w", c.url, err)
	}

	if err := start(attemptFirst); err != nil {
		return nil, nil, err
	}
	var hedge *time.Timer
	var hedgeC <-chan time.Time
	if c.hedgeDelay > 0 {
		hedge = time.NewTimer(c.hedgeDelay)
		defer hedge.Stop()
		hedgeC = hedge.C
	}
	for {
		select {
		case <-hedgeC:
			hedgeC = nil
			if hedged || inflight == 0 {
				continue
			}
			// The hedge is a request of its own: it holds its own worst
			// case. Refused, the call waits on the first one alone.
			if err := start(attemptHedge); err != nil {
				logging.Ctx(ctx).Warnf("[rerank] no hedge after %s: %v", c.hedgeDelay, err)
				continue
			}
			hedged = true
			logging.Ctx(ctx).Infof("[rerank] no answer after %s; hedging", c.hedgeDelay)

		case o := <-out:
			inflight--
			if o.err == nil {
				done()
				span.SetAttributes(
					attribute.String("rag.rerank.winner", o.kind),
					attribute.Int64("rag.rerank.winner_latency_ms", o.latency.Milliseconds()),
				)
				if o.kind != attemptFirst {
					logging.Ctx(ctx).Infof("[rerank] answered by the %s after %s (%d attempts)", o.kind, o.latency.Round(time.Millisecond), attempts)
				}
				meta := o.meta
				return o.results, &meta, nil
			}
			// A refusal the identical request beside it would get too.
			if o.status >= 400 && o.status < 500 && o.status != http.StatusTooManyRequests {
				return fail(o.err)
			}
			if inflight > 0 {
				continue // the other request may still answer
			}
			wait, ok := c.retryWait(ctx, o, retried, deadline)
			if !ok {
				return fail(o.err)
			}
			logging.Ctx(ctx).Warnf("[rerank] %s request failed (%v); retrying in %s", o.kind, o.err, wait)
			if wait > 0 {
				t := time.NewTimer(wait)
				select {
				case <-t.C:
				case <-ctx.Done():
					t.Stop()
					return fail(errors.Join(o.err, ctx.Err()))
				}
			}
			if err := start(attemptRetry); err != nil {
				return fail(errors.Join(o.err, err))
			}
			retried = true
			// A retry that stalls can be hedged too, if the call has not yet.
			if hedge != nil && !hedged {
				hedge.Reset(c.hedgeDelay)
				hedgeC = hedge.C
			}

		case <-ctx.Done():
			return fail(ctx.Err())
		}
	}
}

// retryWait says whether a call whose last request in flight ended in o may
// retry, and after how long: once per call, at once after a 5xx or a broken
// connection, after the named wait on a 429; never after a timeout or
// another 4xx, nor when the retry would not have minRetryBudget before the
// deadline.
func (c *caller) retryWait(ctx context.Context, o outcome, retried bool, deadline time.Time) (time.Duration, bool) {
	if !c.retry || retried || ctx.Err() != nil {
		return 0, false
	}
	var wait time.Duration
	switch {
	case o.status == http.StatusTooManyRequests:
		wait = o.retryAfter
		if wait <= 0 {
			wait = defaultRetryAfter
		}
	case o.status >= 500:
	case o.status != 0:
		return 0, false
	case isTimeout(o.err):
		return 0, false
	}
	if time.Until(deadline) < wait+minRetryBudget {
		return 0, false
	}
	return wait, true
}

func isTimeout(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

// attempt sends one request and reports how it ended on out, after
// recording its usage and releasing its hold.
func (c *caller) attempt(ctx context.Context, kind string, body []byte, estimate int64, release func(), out chan<- outcome) {
	defer c.running.Done()
	defer release()
	began := time.Now()
	o := c.post(ctx, body, estimate)
	o.kind, o.latency = kind, time.Since(began)
	out <- o
}

// post sends one rerank request and records its usage (see rerank).
func (c *caller) post(ctx context.Context, body []byte, estimate int64) outcome {
	var wrote atomic.Bool
	traced := httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		WroteRequest: func(info httptrace.WroteRequestInfo) {
			if info.Err == nil {
				wrote.Store(true)
			}
		},
	})
	req, err := http.NewRequestWithContext(traced, http.MethodPost, c.url, bytes.NewReader(body))
	if err != nil {
		return outcome{err: err}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	// A token-minting transport sets its own Authorization header.
	if c.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		if wrote.Load() {
			c.record(ctx, c.lostEvent(estimate))
		}
		return outcome{err: err}
	}
	defer resp.Body.Close()
	raw, readErr := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if resp.StatusCode != http.StatusOK {
		return outcome{
			status:     resp.StatusCode,
			retryAfter: retryAfter(resp.Header),
			err:        &aiprovider.StatusError{Kind: "rerank", Status: resp.StatusCode, Body: string(raw)},
		}
	}
	if readErr != nil {
		c.record(ctx, c.lostEvent(estimate))
		return outcome{err: fmt.Errorf("read response: %w", readErr)}
	}
	var parsed cohere.V2RerankResponse
	if err := json.Unmarshal(raw, &parsed); err != nil {
		c.record(ctx, c.lostEvent(estimate))
		return outcome{err: fmt.Errorf("decode response: %w", err)}
	}
	results, meta := fromResponse(&parsed)
	c.record(ctx, c.usageEvent(meta, estimate))
	return outcome{results: results, meta: meta}
}

func fromResponse(resp *cohere.V2RerankResponse) ([]Result, Meta) {
	results := make([]Result, 0, len(resp.Results))
	for _, r := range resp.Results {
		if r == nil {
			continue
		}
		results = append(results, Result{Index: r.Index, RelevanceScore: r.RelevanceScore})
	}
	var meta Meta
	if m := resp.Meta; m != nil {
		if bu := m.BilledUnits; bu != nil && bu.SearchUnits != nil {
			meta.SearchUnits = int(*bu.SearchUnits)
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
	return results, meta
}

// retryAfter reads the wait a throttled response asks for, from
// retry-after-ms or Retry-After (seconds or an HTTP date); 0 when it names
// none.
func retryAfter(h http.Header) time.Duration {
	if v := h.Get("retry-after-ms"); v != "" {
		if ms, err := strconv.Atoi(v); err == nil && ms > 0 {
			return time.Duration(ms) * time.Millisecond
		}
	}
	if v := h.Get("Retry-After"); v != "" {
		if secs, err := strconv.Atoi(v); err == nil && secs > 0 {
			return time.Duration(secs) * time.Second
		}
		if t, err := http.ParseTime(v); err == nil {
			return max(0, time.Until(t))
		}
	}
	return 0
}
