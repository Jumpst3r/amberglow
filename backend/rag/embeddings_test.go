package rag

import (
	"context"
	"encoding/json"
	"github.com/Jumpst3r/amberglow/backend/aiusage"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Jumpst3r/amberglow/backend/aiprovider"
)

// TestEmbedTextsConcurrencyBound verifies that EmbedTextsCtx respects the
// process-wide EMBEDDING_CONCURRENCY gate.
func TestEmbedTextsConcurrencyBound(t *testing.T) {
	const limit = 3

	var inFlight int64
	var maxObserved int64

	handler := func(w http.ResponseWriter, r *http.Request) {
		cur := atomic.AddInt64(&inFlight, 1)
		for {
			prev := atomic.LoadInt64(&maxObserved)
			if cur <= prev || atomic.CompareAndSwapInt64(&maxObserved, prev, cur) {
				break
			}
		}
		time.Sleep(50 * time.Millisecond)
		atomic.AddInt64(&inFlight, -1)

		var req embeddingRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		resp := embeddingResponse{}
		for range req.Input {
			resp.Data = append(resp.Data, struct {
				Embedding []float32 `json:"embedding"`
			}{Embedding: []float32{0.1, 0.2, 0.3}})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	}

	srv := httptest.NewServer(http.HandlerFunc(handler))
	defer srv.Close()

	useTestEmbeddings(t, srv.URL)
	t.Setenv("EMBEDDING_CONCURRENCY", "3")

	// Reset the lazy-init gate so this test sees its own EMBEDDING_CONCURRENCY.
	embeddingSem = nil
	embeddingSemOnce = sync.Once{}

	embeddingClient = srv.Client()

	// 200 texts → 4 batches of 64 + 1 of 8 = 5 batches > limit.
	texts := make([]string, 200)
	for i := range texts {
		texts[i] = strings.Repeat("x", 8)
	}

	out, err := EmbedTextsCtx(context.Background(), texts)
	if err != nil {
		t.Fatalf("EmbedTextsCtx: %v", err)
	}
	if len(out) != len(texts) {
		t.Fatalf("got %d embeddings, want %d", len(out), len(texts))
	}

	got := atomic.LoadInt64(&maxObserved)
	if got > int64(limit) {
		t.Fatalf("max in-flight %d exceeded EMBEDDING_CONCURRENCY=%d", got, limit)
	}
	if got < 2 {
		t.Fatalf("max in-flight %d suggests concurrency was not exercised", got)
	}
}

// TestEmbedTextsRetriesOn429 verifies a batch that hits a 429 rate limit
// waits (honoring retry-after-ms) and retries instead of failing the request.
func TestEmbedTextsRetriesOn429(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const failBeforeSuccess = 3 // 429 this many times, then 200

		var calls int64
		handler := func(w http.ResponseWriter, r *http.Request) {
			n := atomic.AddInt64(&calls, 1)
			if n <= failBeforeSuccess {
				// retry-after-ms keeps the test fast while exercising the header path.
				w.Header().Set("retry-after-ms", "5")
				http.Error(w, `{"error":{"code":"429","message":"rate limited"}}`, http.StatusTooManyRequests)
				return
			}
			var req embeddingRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			resp := embeddingResponse{}
			for range req.Input {
				resp.Data = append(resp.Data, struct {
					Embedding []float32 `json:"embedding"`
				}{Embedding: []float32{0.1, 0.2, 0.3}})
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(resp)
		}

		useInMemoryEmbeddings(t, handler)

		out, err := EmbedTextsCtx(context.Background(), []string{"hello"})
		if err != nil {
			t.Fatalf("EmbedTextsCtx should retry past 429s, got error: %v", err)
		}
		if len(out) != 1 {
			t.Fatalf("got %d embeddings, want 1", len(out))
		}
		if n := atomic.LoadInt64(&calls); n != failBeforeSuccess+1 {
			t.Fatalf("expected %d calls (%d × 429 + 1 × 200), got %d", failBeforeSuccess+1, failBeforeSuccess, n)
		}
	})
}

// TestEmbeddingRetryBudgets locks in that 429s get the larger budget so a bulk
// re-embed rides out a sustained rate-limit window, while 5xx stays modest.
func TestEmbeddingRetryBudgets(t *testing.T) {
	if got := maxRetriesForStatus(http.StatusTooManyRequests); got != embeddingRateLimitMaxRetries {
		t.Fatalf("429 budget = %d, want %d", got, embeddingRateLimitMaxRetries)
	}
	if got := maxRetriesForStatus(http.StatusServiceUnavailable); got != embeddingMaxRetries {
		t.Fatalf("503 budget = %d, want %d", got, embeddingMaxRetries)
	}
	if embeddingRateLimitMaxRetries <= embeddingMaxRetries {
		t.Fatalf("rate-limit budget %d should exceed generic budget %d",
			embeddingRateLimitMaxRetries, embeddingMaxRetries)
	}
}

// TestCapRetryAfter verifies a server Retry-After is honored up to the ceiling
// and that malformed values fall back rather than parking the worker.
func TestCapRetryAfter(t *testing.T) {
	if got := capRetryAfter(45 * time.Second); got != 45*time.Second {
		t.Fatalf("in-range Retry-After = %s, want 45s", got)
	}
	if got := capRetryAfter(10 * time.Minute); got != embeddingRetryAfterMax {
		t.Fatalf("oversized Retry-After = %s, want cap %s", got, embeddingRetryAfterMax)
	}
	if got := capRetryAfter(0); got != embeddingFallbackRetry {
		t.Fatalf("zero Retry-After = %s, want fallback %s", got, embeddingFallbackRetry)
	}
}

// TestEmbedTextsOneCallCannotHogTheGate verifies a call with many batches
// holds at most embeddingPerCallConcurrency gate slots, so a small call
// started after it (another document, a chat query) is served promptly
// instead of waiting behind every queued batch.
func TestEmbedTextsOneCallCannotHogTheGate(t *testing.T) {
	t.Setenv("EMBEDDING_CONCURRENCY", "8")
	synctest.Test(t, func(t *testing.T) {
		const bigBatches = 80
		var bigInFlight, bigMax int64

		handler := func(w http.ResponseWriter, r *http.Request) {
			var req embeddingRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			big := len(req.Input) == embeddingBatchSize
			if big {
				cur := atomic.AddInt64(&bigInFlight, 1)
				for {
					prev := atomic.LoadInt64(&bigMax)
					if cur <= prev || atomic.CompareAndSwapInt64(&bigMax, prev, cur) {
						break
					}
				}
			}
			time.Sleep(50 * time.Millisecond)
			if big {
				atomic.AddInt64(&bigInFlight, -1)
			}
			resp := embeddingResponse{}
			for range req.Input {
				resp.Data = append(resp.Data, struct {
					Embedding []float32 `json:"embedding"`
				}{Embedding: []float32{0.1}})
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(resp)
		}

		useInMemoryEmbeddings(t, handler)

		bigDone := make(chan error, 1)
		go func() {
			_, err := EmbedTextsCtx(context.Background(), make([]string, bigBatches*embeddingBatchSize))
			bigDone <- err
		}()
		time.Sleep(20 * time.Millisecond) // let the big call queue its batches

		start := time.Now()
		if _, err := EmbedTextsCtx(context.Background(), []string{"query"}); err != nil {
			t.Fatalf("small call: %v", err)
		}
		// One request is 50ms. Behind 80 queued batches on an 8-slot gate it
		// would take about 500ms.
		if waited := time.Since(start); waited > 250*time.Millisecond {
			t.Fatalf("small call took %v behind a %d-batch call", waited, bigBatches)
		}

		if err := <-bigDone; err != nil {
			t.Fatalf("big call: %v", err)
		}
		if got := atomic.LoadInt64(&bigMax); got > embeddingPerCallConcurrency {
			t.Fatalf("one call had %d batches in flight, want at most %d", got, embeddingPerCallConcurrency)
		}
	})
}

// TestEmbedTextsReleasesGateDuringRetryWait verifies a batch waiting out a
// 429's Retry-After does not hold a gate slot: with a one-slot gate, a second
// call is served while the first sleeps instead of queueing behind the wait.
func TestEmbedTextsReleasesGateDuringRetryWait(t *testing.T) {
	t.Setenv("EMBEDDING_CONCURRENCY", "1")
	synctest.Test(t, func(t *testing.T) {
		var throttled int64
		handler := func(w http.ResponseWriter, r *http.Request) {
			var req embeddingRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			if req.Input[0] == "throttled" && atomic.AddInt64(&throttled, 1) == 1 {
				w.Header().Set("retry-after-ms", "1500")
				http.Error(w, "rate limited", http.StatusTooManyRequests)
				return
			}
			resp := embeddingResponse{}
			for range req.Input {
				resp.Data = append(resp.Data, struct {
					Embedding []float32 `json:"embedding"`
				}{Embedding: []float32{0.1}})
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(resp)
		}

		useInMemoryEmbeddings(t, handler)

		throttledDone := make(chan error, 1)
		go func() {
			_, err := EmbedTextsCtx(context.Background(), []string{"throttled"})
			throttledDone <- err
		}()
		for atomic.LoadInt64(&throttled) == 0 {
			time.Sleep(5 * time.Millisecond)
		}
		time.Sleep(50 * time.Millisecond) // let it reach the retry wait

		start := time.Now()
		if _, err := EmbedTextsCtx(context.Background(), []string{"query"}); err != nil {
			t.Fatalf("second call: %v", err)
		}
		if waited := time.Since(start); waited > time.Second {
			t.Fatalf("second call took %v: the throttled batch held the gate through its retry wait", waited)
		}
		if err := <-throttledDone; err != nil {
			t.Fatalf("throttled call: %v", err)
		}
	})
}

// useInMemoryEmbeddings has a handler answer embedding calls, behind a new
// gate. Both are put back after the test: a channel made in a synctest bubble
// cannot be used outside it.
func useInMemoryEmbeddings(t *testing.T, handler http.HandlerFunc) {
	t.Helper()
	useTestEmbeddings(t, "http://embeddings.test")
	prev := embeddingClient
	resetGate := func() {
		embeddingSem = nil
		embeddingSemOnce = sync.Once{}
	}
	resetGate()
	embeddingClient = &http.Client{Transport: inMemory(handler)}
	t.Cleanup(func() {
		resetGate()
		embeddingClient = prev
	})
}

// inMemory answers a client's requests by calling a handler directly. With no
// sockets, a test can run in a synctest bubble, whose clock skips the waits.
type inMemory http.HandlerFunc

func (h inMemory) RoundTrip(r *http.Request) (*http.Response, error) {
	w := httptest.NewRecorder()
	h(w, r)
	return w.Result(), nil
}

// useTestEmbeddings points embedding calls at an OpenAI-compatible API at
// base for one test.
func useTestEmbeddings(t *testing.T, base string) {
	t.Helper()
	api := aiprovider.API{
		Name:        "openai",
		URL:         func(op, _ string) string { return base + "/" + op },
		ModelInBody: true,
		Authorize:   func(r *http.Request) { r.Header.Set("Authorization", "Bearer test-key") },
	}
	t.Cleanup(aiprovider.SetForTest(&aiprovider.Config{Embeddings: api, EmbeddingModel: "test-model", EmbeddingDimensions: 3072}))
}

// A response with no usage report is still recorded, estimated from what was
// sent, so it draws on the account's AI credits like any other.
func TestEmbeddingWithoutUsageIsRecordedAsEstimate(t *testing.T) {
	for _, withUsage := range []bool{false, true} {
		handler := func(w http.ResponseWriter, r *http.Request) {
			var req embeddingRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			resp := embeddingResponse{}
			for range req.Input {
				resp.Data = append(resp.Data, struct {
					Embedding []float32 `json:"embedding"`
				}{Embedding: []float32{0.1}})
			}
			out, _ := json.Marshal(resp)
			if withUsage {
				var m map[string]any
				_ = json.Unmarshal(out, &m)
				m["usage"] = map[string]int{"prompt_tokens": 7, "total_tokens": 7}
				out, _ = json.Marshal(m)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(out)
		}
		srv := httptest.NewServer(http.HandlerFunc(handler))
		useTestEmbeddings(t, srv.URL)
		embeddingSem = nil
		embeddingSemOnce = sync.Once{}
		embeddingClient = srv.Client()

		ctx, tally := aiusage.WithTally(context.Background())
		text := strings.Repeat("word ", 400)
		if _, err := EmbedTextsCtx(ctx, []string{text}); err != nil {
			t.Fatal(err)
		}
		srv.Close()
		got := tally.Snapshot()
		want := aiusage.EstimateTokens(len(text))
		if withUsage {
			want = 7
		}
		if got.Calls != 1 || got.InputTokens != want {
			t.Errorf("usage reported %v: recorded %d calls, %d input tokens; want 1 call, %d", withUsage, got.Calls, got.InputTokens, want)
		}
	}
}
