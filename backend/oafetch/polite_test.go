package oafetch

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/time/rate"
)

func unpaced(t *testing.T) {
	t.Helper()
	oldRate, oldBackoff := defaultRate, baseBackoff
	defaultRate, baseBackoff = rate.Inf, time.Millisecond
	limitersMu.Lock()
	limiters = map[string]*rate.Limiter{}
	limitersMu.Unlock()
	t.Cleanup(func() {
		defaultRate, baseBackoff = oldRate, oldBackoff
		limitersMu.Lock()
		limiters = map[string]*rate.Limiter{}
		limitersMu.Unlock()
	})
}

func TestGetRetriesAfterServiceUnavailable(t *testing.T) {
	unpaced(t)
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.Write([]byte("%PDF-1.7"))
	}))
	defer srv.Close()

	resp, err := Get(context.Background(), srv.Client(), srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || calls.Load() != 2 {
		t.Errorf("status %d after %d calls, want 200 after 2", resp.StatusCode, calls.Load())
	}
}

func TestGetGivesUpOnALongRetryAfter(t *testing.T) {
	unpaced(t)
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Retry-After", "3600")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()

	_, err := Get(context.Background(), srv.Client(), srv.URL, nil)
	if !errors.Is(err, ErrBusy) || calls.Load() != 1 {
		t.Errorf("err %v after %d calls, want ErrBusy after 1", err, calls.Load())
	}
}

func TestGetStopsRetryingAfterMaxRetries(t *testing.T) {
	unpaced(t)
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()

	resp, err := Get(context.Background(), srv.Client(), srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusTooManyRequests || calls.Load() != maxRetries+1 {
		t.Errorf("status %d after %d calls", resp.StatusCode, calls.Load())
	}
}

func TestArxivAliasesShareOneLimiter(t *testing.T) {
	unpaced(t)
	if limiterFor("export.arxiv.org") != limiterFor("arxiv.org") || limiterFor("www.arxiv.org") != limiterFor("arxiv.org") {
		t.Error("arXiv hosts are paced separately")
	}
	if limiterFor("arxiv.org").Limit() != rate.Every(3*time.Second) {
		t.Errorf("arXiv limit = %v", limiterFor("arxiv.org").Limit())
	}
	if limiterFor("biorxiv.org") == limiterFor("medrxiv.org") {
		t.Error("bioRxiv and medRxiv share a limiter")
	}
}

func TestGetReportsBusyWhenTheQueueOutlastsTheDeadline(t *testing.T) {
	unpaced(t)
	l := limiterFor("arxiv.org")
	l.Allow() // spend the burst: the next token is three seconds away
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if _, err := Get(ctx, http.DefaultClient, "https://arxiv.org/pdf/2101.00001", nil); !errors.Is(err, ErrBusy) {
		t.Errorf("err = %v, want ErrBusy", err)
	}
}

func TestRetryWait(t *testing.T) {
	unpaced(t)
	if got := retryWait("7", 0); got != 7*time.Second {
		t.Errorf("seconds: %v", got)
	}
	if got := retryWait("", 2); got != 4*time.Millisecond {
		t.Errorf("backoff: %v", got)
	}
	future := time.Now().Add(30 * time.Second).UTC().Format(http.TimeFormat)
	if got := retryWait(future, 0); got < 25*time.Second || got > 31*time.Second {
		t.Errorf("date: %v", got)
	}
}

// One account's long import must not take a host's whole budget: with a
// download of another account waiting, the next turn is that account's.
func TestGetSharesAHostBetweenAccounts(t *testing.T) {
	unpaced(t)
	var mu sync.Mutex
	var order []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		order = append(order, r.URL.Query().Get("who"))
		mu.Unlock()
		w.Write([]byte("%PDF-1.7"))
	}))
	defer srv.Close()

	// Paced, so the requests reach the server in the order they got their
	// turns.
	u, _ := url.Parse(srv.URL)
	limitersMu.Lock()
	limiters[hostKey(u.Hostname())] = rate.NewLimiter(rate.Every(40*time.Millisecond), 1)
	limitersMu.Unlock()
	// Hold the host's only turn while the waiters line up behind it.
	hold, err := turnFor(u.Hostname()).Acquire(context.Background(), "holder")
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	get := func(who, account string) {
		before := turnFor(u.Hostname()).Waiting()
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp, err := Get(ForRequester(context.Background(), account), srv.Client(), srv.URL+"?who="+who, nil)
			if err != nil {
				t.Errorf("%s: %v", who, err)
				return
			}
			resp.Body.Close()
		}()
		for turnFor(u.Hostname()).Waiting() == before {
			time.Sleep(time.Millisecond)
		}
	}
	get("bulk1", "bulk@example.com")
	get("bulk2", "bulk@example.com")
	get("bulk3", "bulk@example.com")
	get("click", "reader@example.com")
	hold()
	wg.Wait()

	want := []string{"bulk1", "click", "bulk2", "bulk3"}
	for i := range want {
		if i >= len(order) || order[i] != want[i] {
			t.Fatalf("requests reached the host in order %v, want %v", order, want)
		}
	}
}
