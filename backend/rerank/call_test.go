package rerank

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.opentelemetry.io/otel/attribute"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/Jumpst3r/amberglow/backend/aiprovider"
	"github.com/Jumpst3r/amberglow/backend/aiusage"
)

const okBody = `{"results":[{"index":1,"relevance_score":0.9},{"index":0,"relevance_score":0.2}],` +
	`"meta":{"billed_units":{"search_units":1}}}`

// ledger stands in for aiusage.Hold and aiusage.Record: it counts holds and
// their releases, and keeps what was recorded.
type ledger struct {
	mu       sync.Mutex
	holds    int
	releases int
	events   []aiusage.Event
	// refuse, when set, refuses the hold with this number (1-based).
	refuse int
}

func (l *ledger) hold(_ context.Context, _ string, worst aiusage.PricedUsage) (func(), error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.holds++
	if l.holds == l.refuse {
		return func() {}, aiusage.ErrAICreditsUnavailable
	}
	if worst.SearchUnits <= 0 {
		panic("hold without search units")
	}
	return func() {
		l.mu.Lock()
		l.releases++
		l.mu.Unlock()
	}, nil
}

func (l *ledger) record(_ context.Context, e aiusage.Event) {
	l.mu.Lock()
	l.events = append(l.events, e)
	l.mu.Unlock()
}

// harness is a caller pointed at a test server whose handler answers the
// n-th request (1-based) with handle(n).
type harness struct {
	t        *testing.T
	c        *caller
	ledger   *ledger
	requests atomic.Int32
	spans    *tracetest.SpanRecorder
	tp       *sdktrace.TracerProvider
}

func newHarness(t *testing.T, hedge time.Duration, handle func(n int, w http.ResponseWriter, r *http.Request)) *harness {
	t.Helper()
	h := &harness{t: t, ledger: &ledger{}, spans: tracetest.NewSpanRecorder()}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer test-key" {
			t.Errorf("request %s, Authorization %q", r.Method, r.Header.Get("Authorization"))
		}
		var req struct {
			Model     string   `json:"model"`
			Query     string   `json:"query"`
			Documents []string `json:"documents"`
			TopN      int      `json:"top_n"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Model != "rerank-test" || len(req.Documents) != 2 || req.TopN != 2 {
			t.Errorf("request body %+v (%v)", req, err)
		}
		handle(int(h.requests.Add(1)), w, r)
	}))
	t.Cleanup(srv.Close)
	h.c = newCaller(srv.Client(), srv.URL+"/v2/rerank", "test-key", "rerank-test", "test")
	h.c.hedgeDelay = hedge
	h.c.hold, h.c.record = h.ledger.hold, h.ledger.record
	h.tp = sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(h.spans))
	return h
}

// call reranks two documents under a rag.rerank span and waits for every
// attempt to have recorded its usage and released its hold.
func (h *harness) call() ([]Result, *Meta, error, time.Duration) {
	ctx, span := h.tp.Tracer("test").Start(context.Background(), "rag.rerank")
	began := time.Now()
	res, meta, err := h.c.rerank(ctx, "how do enclaves keep time", []string{"a passage", "another passage"}, 2)
	took := time.Since(began)
	span.End()
	h.c.running.Wait()
	return res, meta, err, took
}

// attrs returns the rag.rerank span's attributes.
func (h *harness) attrs() map[attribute.Key]attribute.Value {
	h.t.Helper()
	ended := h.spans.Ended()
	if len(ended) != 1 {
		h.t.Fatalf("%d spans ended, want 1", len(ended))
	}
	m := map[attribute.Key]attribute.Value{}
	for _, kv := range ended[0].Attributes() {
		m[kv.Key] = kv.Value
	}
	return m
}

func (h *harness) wantTrace(hedged bool, attempts int, winner string) {
	h.t.Helper()
	a := h.attrs()
	if a["rag.rerank.hedged"].AsBool() != hedged || a["rag.rerank.attempts"].AsInt64() != int64(attempts) ||
		a["rag.rerank.winner"].AsString() != winner {
		h.t.Errorf("span: hedged=%v attempts=%v winner=%q; want %v, %d, %q",
			a["rag.rerank.hedged"].AsBool(), a["rag.rerank.attempts"].AsInt64(), a["rag.rerank.winner"].AsString(),
			hedged, attempts, winner)
	}
	if _, ok := a["rag.rerank.winner_latency_ms"]; ok != (winner != "") {
		h.t.Errorf("winner latency traced: %v, want %v", ok, winner != "")
	}
}

// wantLedger checks the holds made, that each was released, and the usage
// recorded: exact search units and estimated ones.
func (h *harness) wantLedger(holds, exact, estimated int) {
	h.t.Helper()
	l := h.ledger
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.holds != holds || l.releases != holds {
		h.t.Errorf("%d holds, %d released; want %d of each", l.holds, l.releases, holds)
	}
	var gotExact, gotEstimated int
	for _, e := range l.events {
		if e.BillingUnit != "search_unit" || e.BilledUnits < 1 || e.Model != "rerank-test" {
			h.t.Errorf("recorded %+v", e)
		}
		if e.Estimated {
			gotEstimated++
		} else {
			gotExact++
		}
	}
	if gotExact != exact || gotEstimated != estimated {
		h.t.Errorf("recorded %d exact, %d estimated; want %d, %d: %+v", gotExact, gotEstimated, exact, estimated, l.events)
	}
}

func wantRanked(t *testing.T, res []Result, meta *Meta, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("rerank: %v", err)
	}
	if len(res) != 2 || res[0].Index != 1 || res[0].RelevanceScore != 0.9 || meta == nil || meta.SearchUnits != 1 {
		t.Fatalf("results %+v, meta %+v", res, meta)
	}
}

// stall holds a request until the client gives up on it and reports that.
func stall(r *http.Request, gaveUp chan<- struct{}) {
	select {
	case <-r.Context().Done():
		if gaveUp != nil {
			close(gaveUp)
		}
	case <-time.After(10 * time.Second):
	}
}

// A first request that stalls is overtaken by the hedge, and cancelled once
// the hedge answers. Both held credits; the hedge records what it billed and
// the cancelled request, which the reranker received, its estimate.
func TestHedgeOvertakesStalledRequest(t *testing.T) {
	cancelled := make(chan struct{})
	h := newHarness(t, 50*time.Millisecond, func(n int, w http.ResponseWriter, r *http.Request) {
		if n == 1 {
			stall(r, cancelled)
			return
		}
		w.Write([]byte(okBody))
	})
	res, meta, err, took := h.call()
	wantRanked(t, res, meta, err)
	if took > 2*time.Second {
		t.Errorf("took %s", took)
	}
	select {
	case <-cancelled:
	case <-time.After(2 * time.Second):
		t.Fatal("the stalled first request was not cancelled")
	}
	if n := h.requests.Load(); n != 2 {
		t.Errorf("%d requests, want 2", n)
	}
	h.wantTrace(true, 2, attemptHedge)
	h.wantLedger(2, 1, 1)
}

// When both requests stall the call ends at its deadline, as before hedging,
// and falls back on the caller's side.
func TestBothStalledEndAtDeadline(t *testing.T) {
	h := newHarness(t, 50*time.Millisecond, func(_ int, _ http.ResponseWriter, r *http.Request) { stall(r, nil) })
	h.c.budget = 300 * time.Millisecond
	_, _, err, took := h.call()
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err %v, want the deadline", err)
	}
	if took < 300*time.Millisecond || took > 2*time.Second {
		t.Errorf("took %s, want the 300 ms budget", took)
	}
	if n := h.requests.Load(); n != 2 {
		t.Errorf("%d requests, want first and hedge only", n)
	}
	h.wantTrace(true, 2, "")
	h.wantLedger(2, 0, 2)
}

// A 5xx is retried at once; the refused request is not billed.
func TestServerErrorRetried(t *testing.T) {
	h := newHarness(t, time.Second, func(n int, w http.ResponseWriter, _ *http.Request) {
		if n == 1 {
			http.Error(w, `{"message":"upstream unavailable"}`, http.StatusServiceUnavailable)
			return
		}
		w.Write([]byte(okBody))
	})
	res, meta, err, took := h.call()
	wantRanked(t, res, meta, err)
	if took > 500*time.Millisecond {
		t.Errorf("took %s; a 5xx retries at once", took)
	}
	h.wantTrace(false, 2, attemptRetry)
	h.wantLedger(2, 1, 0)
}

// A second failure is not retried again.
func TestRetriedOnce(t *testing.T) {
	h := newHarness(t, time.Second, func(_ int, w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "bad gateway", http.StatusBadGateway)
	})
	_, _, err, _ := h.call()
	var se *aiprovider.StatusError
	if !errors.As(err, &se) || se.Status != http.StatusBadGateway {
		t.Fatalf("err %v, want the 502", err)
	}
	if n := h.requests.Load(); n != 2 {
		t.Errorf("%d requests, want 2", n)
	}
	h.wantLedger(2, 0, 0)
}

// A 4xx other than 429 is the request's fault: retrying it gets the same.
func TestClientErrorNotRetried(t *testing.T) {
	h := newHarness(t, time.Second, func(_ int, w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"message":"invalid request"}`, http.StatusBadRequest)
	})
	_, _, err, _ := h.call()
	var se *aiprovider.StatusError
	if !errors.As(err, &se) || se.Status != http.StatusBadRequest {
		t.Fatalf("err %v, want the 400", err)
	}
	if n := h.requests.Load(); n != 1 {
		t.Errorf("%d requests, want 1", n)
	}
	h.wantTrace(false, 1, "")
	h.wantLedger(1, 0, 0)
}

// A 429 is retried after the wait it names, when that fits the deadline.
func TestThrottledRetriedAfterRetryAfter(t *testing.T) {
	h := newHarness(t, 0, func(n int, w http.ResponseWriter, _ *http.Request) {
		if n == 1 {
			w.Header().Set("Retry-After", "1")
			http.Error(w, "rate limited", http.StatusTooManyRequests)
			return
		}
		w.Write([]byte(okBody))
	})
	h.c.budget = 5 * time.Second
	res, meta, err, took := h.call()
	wantRanked(t, res, meta, err)
	if took < time.Second || took > 3*time.Second {
		t.Errorf("took %s, want the 1 s Retry-After", took)
	}
	h.wantTrace(false, 2, attemptRetry)
	h.wantLedger(2, 1, 0)
}

// A 429 asking for longer than the deadline leaves fails at once.
func TestThrottledPastDeadlineFails(t *testing.T) {
	h := newHarness(t, 0, func(_ int, w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "30")
		http.Error(w, "rate limited", http.StatusTooManyRequests)
	})
	_, _, err, took := h.call()
	var se *aiprovider.StatusError
	if !errors.As(err, &se) || se.Status != http.StatusTooManyRequests {
		t.Fatalf("err %v, want the 429", err)
	}
	if took > time.Second {
		t.Errorf("took %s; the wait does not fit, so no waiting", took)
	}
	if n := h.requests.Load(); n != 1 {
		t.Errorf("%d requests, want 1", n)
	}
}

// With the hedge off, a slow request is waited for alone.
func TestHedgeOff(t *testing.T) {
	h := newHarness(t, 0, func(_ int, w http.ResponseWriter, _ *http.Request) {
		time.Sleep(200 * time.Millisecond)
		w.Write([]byte(okBody))
	})
	res, meta, err, _ := h.call()
	wantRanked(t, res, meta, err)
	if n := h.requests.Load(); n != 1 {
		t.Errorf("%d requests, want 1", n)
	}
	h.wantTrace(false, 1, attemptFirst)
	h.wantLedger(1, 1, 0)
}

// A hedge whose hold is refused is not sent; the call waits on the first.
func TestHedgeNeedsItsOwnHold(t *testing.T) {
	h := newHarness(t, 50*time.Millisecond, func(_ int, w http.ResponseWriter, _ *http.Request) {
		time.Sleep(300 * time.Millisecond)
		w.Write([]byte(okBody))
	})
	h.ledger.refuse = 2
	res, meta, err, _ := h.call()
	wantRanked(t, res, meta, err)
	if n := h.requests.Load(); n != 1 {
		t.Errorf("%d requests, want 1: the hedge had no hold", n)
	}
	h.wantTrace(false, 1, attemptFirst)
	h.ledger.mu.Lock()
	defer h.ledger.mu.Unlock()
	if h.ledger.holds != 2 || h.ledger.releases != 1 || len(h.ledger.events) != 1 {
		t.Errorf("holds %d, releases %d, events %d", h.ledger.holds, h.ledger.releases, len(h.ledger.events))
	}
}

// Without a hold for the first request nothing is sent.
func TestFirstHoldRefused(t *testing.T) {
	h := newHarness(t, 50*time.Millisecond, func(_ int, w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(okBody))
	})
	h.ledger.refuse = 1
	_, _, err, _ := h.call()
	if !errors.Is(err, aiusage.ErrAICreditsUnavailable) {
		t.Fatalf("err %v", err)
	}
	if n := h.requests.Load(); n != 0 {
		t.Errorf("%d requests, want none", n)
	}
}

func TestRetryAfterHeader(t *testing.T) {
	for _, tc := range []struct {
		name, value string
		want        time.Duration
	}{
		{"Retry-After", "2", 2 * time.Second},
		{"retry-after-ms", "250", 250 * time.Millisecond},
		{"Retry-After", "soon", 0},
	} {
		h := http.Header{}
		h.Set(tc.name, tc.value)
		if got := retryAfter(h); got != tc.want {
			t.Errorf("%s: %s = %s, want %s", tc.name, tc.value, got, tc.want)
		}
	}
}

func TestHedgeDelayFromEnv(t *testing.T) {
	for _, tc := range []struct {
		v    string
		want time.Duration
		err  bool
	}{
		{"", defaultHedgeDelay, false},
		{"0", 0, false},
		{"800", 800 * time.Millisecond, false},
		{"-1", 0, true},
		{"1.5s", 0, true},
	} {
		t.Setenv(HedgeEnv, tc.v)
		got, err := hedgeDelayFromEnv()
		if (err != nil) != tc.err || got != tc.want {
			t.Errorf("%s=%q: %s, %v", HedgeEnv, tc.v, got, err)
		}
	}
}
