package middleware

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"
)

// These tests exercise the path taken when the shared bucket store is not
// reachable — which is what a unit test without a database is. The point is
// that limiting still happens then, rather than silently disappearing.

func newTestRouter(handlers ...gin.HandlerFunc) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/t", append(handlers, func(c *gin.Context) { c.Status(http.StatusOK) })...)
	return r
}

func get(t *testing.T, r *gin.Engine) int {
	t.Helper()
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/t", nil)
	req.RemoteAddr = "203.0.113.7:1234"
	r.ServeHTTP(w, req)
	return w.Code
}

func TestRateLimiterRefusesOnceTheBudgetIsSpent(t *testing.T) {
	// Burst 4 halves to 2 in the in-process fallback, and a zero refill rate
	// means nothing comes back during the test.
	r := newTestRouter(RateLimiter(Limit{Name: "test.spend", RPS: 0, Burst: 4, Cost: 1}))

	if code := get(t, r); code != http.StatusOK {
		t.Fatalf("first request: got %d, want 200", code)
	}
	if code := get(t, r); code != http.StatusOK {
		t.Fatalf("second request: got %d, want 200", code)
	}
	if code := get(t, r); code != http.StatusTooManyRequests {
		t.Fatalf("third request: got %d, want 429", code)
	}
}

func TestRateLimiterCostSpendsMore(t *testing.T) {
	// Same bucket as above, but one request costs the whole fallback burst.
	r := newTestRouter(RateLimiter(Limit{Name: "test.cost", RPS: 0, Burst: 4, Cost: 2}))

	if code := get(t, r); code != http.StatusOK {
		t.Fatalf("first request: got %d, want 200", code)
	}
	if code := get(t, r); code != http.StatusTooManyRequests {
		t.Fatalf("second request: got %d, want 429", code)
	}
}

func TestRateLimitersDoNotShareBudgets(t *testing.T) {
	// Two named limiters on one caller must not spend from each other: a
	// cheap route being refused because an expensive one was busy was the
	// behaviour of the unnamed limiter this replaced.
	spent := newTestRouter(RateLimiter(Limit{Name: "test.a", RPS: 0, Burst: 2, Cost: 1}))
	other := newTestRouter(RateLimiter(Limit{Name: "test.b", RPS: 0, Burst: 2, Cost: 1}))

	if code := get(t, spent); code != http.StatusOK {
		t.Fatalf("first request on a: got %d, want 200", code)
	}
	if code := get(t, spent); code != http.StatusTooManyRequests {
		t.Fatalf("second request on a: got %d, want 429", code)
	}
	if code := get(t, other); code != http.StatusOK {
		t.Fatalf("request on b: got %d, want 200 (budgets are shared)", code)
	}
}

func TestConcurrencyLimiterCapsInFlightRequests(t *testing.T) {
	gin.SetMode(gin.TestMode)

	release := make(chan struct{})
	entered := make(chan struct{}, 4)

	r := gin.New()
	r.GET("/t", ConcurrencyLimiter("test.concurrency", 2), func(c *gin.Context) {
		entered <- struct{}{}
		<-release
		c.Status(http.StatusOK)
	})

	codes := make([]int, 3)
	var wg sync.WaitGroup

	// Fill both slots and wait until the handlers are actually inside.
	for i := range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			codes[i] = get(t, r)
		}()
	}
	<-entered
	<-entered

	// A third request has nowhere to go.
	codes[2] = get(t, r)
	if codes[2] != http.StatusTooManyRequests {
		t.Fatalf("third concurrent request: got %d, want 429", codes[2])
	}

	close(release)
	wg.Wait()
	for i := range 2 {
		if codes[i] != http.StatusOK {
			t.Errorf("request %d: got %d, want 200", i, codes[i])
		}
	}

	// Slots are returned, so a later request is admitted again.
	release2 := make(chan struct{})
	close(release2)
	if code := get(t, r); code != http.StatusOK {
		t.Errorf("after the in-flight requests finished: got %d, want 200", code)
	}
}
