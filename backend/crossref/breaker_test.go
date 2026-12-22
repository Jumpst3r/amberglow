package crossref

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/time/rate"

	"github.com/Jumpst3r/amberglow/backend/circuitbreaker"
)

func testClient(srv *httptest.Server) *Client {
	return &Client{
		http:    srv.Client(),
		limiter: rate.NewLimiter(rate.Inf, 1),
		breaker: circuitbreaker.NewNamed("crossref-test", cbThreshold, cbCooldown),
		curRate: rate.Inf,
	}
}

// inMemory answers a client's requests by calling a handler directly. With no
// sockets, a test can run in a synctest bubble, whose clock skips the waits.
type inMemory http.HandlerFunc

func (h inMemory) RoundTrip(r *http.Request) (*http.Response, error) {
	w := httptest.NewRecorder()
	h(w, r)
	return w.Result(), nil
}

// Requests Crossref refuses as malformed, which any user's DOI can produce,
// leave the shared breaker closed; server errors still open it.
func TestBreakerIgnoresRefusedRequestsButNotServerErrors(t *testing.T) {
	status := http.StatusBadRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(status) }))
	defer srv.Close()

	c := testClient(srv)
	for i := 0; i < cbThreshold*3; i++ {
		if _, err := c.get(context.Background(), srv.URL+"/works/10.1/bad"); err == nil {
			t.Fatal("a 400 returned no error")
		}
	}
	if !c.breaker.Allow() {
		t.Fatal("refused requests opened the breaker")
	}

	status = http.StatusInternalServerError
	for i := 0; i < cbThreshold; i++ {
		_, _ = c.get(context.Background(), srv.URL+"/works/10.1/x")
	}
	if c.breaker.Allow() {
		t.Fatal("server errors did not open the breaker")
	}
}

func TestPlausibleDOI(t *testing.T) {
	for doi, want := range map[string]bool{
		"10.1038/nature14539":                  true,
		"10.1145/3133956.3134093":              true,
		"10.1/x":                               true,
		"":                                     false,
		"nature14539":                          false,
		"10.1038/":                             false,
		"10./x":                                false,
		"10.1038/has space":                    false,
		"10.1038/" + string(rune(0x01)):        false,
		"10.1038/" + string(make([]byte, 400)): false,
	} {
		if got := plausibleDOI(doi); got != want {
			t.Errorf("plausibleDOI(%q) = %v, want %v", doi, got, want)
		}
	}
}

// The half-open breaker's trial call that is told to retry goes on retrying;
// asking the breaker again would refuse it as a second trial call.
func TestHalfOpenTrialCallRetriesAfterA429(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		answer := inMemory(func(w http.ResponseWriter, r *http.Request) {
			calls++
			if calls == 1 {
				w.Header().Set("Retry-After", "1")
				w.WriteHeader(http.StatusTooManyRequests)
				return
			}
			_, _ = w.Write([]byte(`{}`))
		})

		c := testClient(&httptest.Server{})
		c.http = &http.Client{Transport: answer}
		c.breaker = circuitbreaker.NewNamed("crossref-test", 1, 3*time.Second)
		c.breaker.Failure()
		time.Sleep(3 * time.Second)
		if _, err := c.get(context.Background(), "http://crossref.test/works/10.1/x"); err != nil {
			t.Fatalf("trial call failed: %v", err)
		}
		if calls != 2 || !c.breaker.Allow() {
			t.Fatalf("calls = %d, breaker closed = %v; want 2 calls and a closed breaker", calls, c.breaker.Allow())
		}
	})
}

// A Retry-After past maxRetryAfter is not waited out.
func TestLongRetryAfterIsNotWaitedOut(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "86400")
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	start := time.Now()
	if _, err := testClient(srv).get(ctx, srv.URL+"/works/10.1/x"); err == nil {
		t.Fatal("no error for a day's Retry-After")
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Fatalf("waited %v", took)
	}
}
