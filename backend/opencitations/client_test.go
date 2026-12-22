package opencitations

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// newTestClient returns a Client whose HTTP calls go to the given server.
func newTestClient(srv *httptest.Server) *Client {
	c := NewClient()
	c.http = srv.Client()
	return c
}

// inMemory answers a client's requests by calling a handler directly. With no
// sockets, a test can run in a synctest bubble, whose clock skips the waits.
type inMemory http.HandlerFunc

func (h inMemory) RoundTrip(r *http.Request) (*http.Response, error) {
	w := httptest.NewRecorder()
	h(w, r)
	return w.Result(), nil
}

// citationCountJSON returns a minimal citation-count JSON payload.
func citationCountJSON(count int) string {
	return fmt.Sprintf(`[{"count":"%d"}]`, count)
}

// TestGetRetriesOn429WithRetryAfterHeader verifies that the client honours the
// Retry-After header and retries the request after the specified delay when the
// server returns 429.
func TestGetRetriesOn429WithRetryAfterHeader(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls atomic.Int32

		c := NewClient()
		c.http.Transport = inMemory(func(w http.ResponseWriter, r *http.Request) {
			n := calls.Add(1)
			if n < 3 {
				// Return 429 with a short Retry-After for the first two calls.
				w.Header().Set("Retry-After", "1")
				w.WriteHeader(http.StatusTooManyRequests)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, citationCountJSON(42))
		})

		url := "http://opencitations.test/index/v2/citation-count/doi:10.1000/test"
		body, err := c.get(context.Background(), url)
		if err != nil {
			t.Fatalf("expected no error after retries, got: %v", err)
		}
		if body == nil {
			t.Fatal("expected a non-nil body")
		}

		var result []citationCountResponse
		if err := json.Unmarshal(body, &result); err != nil {
			t.Fatalf("failed to unmarshal body: %v", err)
		}
		if len(result) != 1 || result[0].Count != "42" {
			t.Errorf("unexpected result: %+v", result)
		}

		if got := int(calls.Load()); got != 3 {
			t.Errorf("expected 3 calls (2×429 + 1×200), got %d", got)
		}
	})
}

// TestGetRetriesOn429WithExponentialBackoff verifies that the client uses
// exponential backoff when the server returns 429 without a Retry-After header.
func TestGetRetriesOn429WithExponentialBackoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls atomic.Int32

		c := NewClient()
		c.http.Transport = inMemory(func(w http.ResponseWriter, r *http.Request) {
			n := calls.Add(1)
			if n == 1 {
				w.WriteHeader(http.StatusTooManyRequests)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, citationCountJSON(7))
		})

		c.http.Timeout = 5 * time.Second

		// Without Retry-After the first backoff is 10 s of the bubble's clock;
		// the deadline only keeps a broken retry loop from hanging the run.
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()

		url := "http://opencitations.test/index/v2/citation-count/doi:10.1000/test"
		body, err := c.get(ctx, url)
		if err != nil {
			t.Fatalf("expected no error after retry, got: %v", err)
		}
		if body == nil {
			t.Fatal("expected a non-nil body")
		}

		if got := int(calls.Load()); got != 2 {
			t.Errorf("expected 2 calls (1×429 + 1×200), got %d", got)
		}
	})
}

// TestGetGivesUpAfterMaxRetries verifies that the client returns an error when
// the server keeps returning 429 beyond the retry limit.
func TestGetGivesUpAfterMaxRetries(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls atomic.Int32

		c := NewClient()
		c.http.Transport = inMemory(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
		})

		url := "http://opencitations.test/index/v2/citation-count/doi:10.1000/test"
		_, err := c.get(context.Background(), url)
		if err == nil {
			t.Fatal("expected an error after exhausting retries, got nil")
		}

		// Expect exactly maxRetries+1 calls (initial + maxRetries retries).
		if got := int(calls.Load()); got != maxRetries+1 {
			t.Errorf("expected %d calls, got %d", maxRetries+1, got)
		}
	})
}

// TestGetPaperMetadataBatchChunksAndMaps verifies that the batch metadata
// fetch splits requests into chunks of metaBatchSize and maps each returned
// record back to its DOI via the space-separated `id` field.
func TestGetPaperMetadataBatchChunksAndMaps(t *testing.T) {
	var requests atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		// The path holds the "__"-joined identifiers after /meta/v1/metadata/.
		// Echo back one record per DOI, with an `id` field that carries the DOI
		// (plus an unrelated identifier) just like the real API.
		ids := strings.TrimPrefix(r.URL.Path, "/meta/v1/metadata/")
		var objs []map[string]string
		for _, tok := range strings.Split(ids, "__") {
			doi := strings.TrimPrefix(tok, "doi:")
			objs = append(objs, map[string]string{
				"id":       fmt.Sprintf("doi:%s omid:br/%s", doi, doi),
				"title":    "Title for " + doi,
				"author":   "Doe, Jane [omid:ra/1]",
				"pub_date": "2021-05-01",
				"venue":    "Venue [omid:br/2]",
			})
		}
		w.Header().Set("Content-Type", "application/json")
		b, _ := json.Marshal(objs)
		w.Write(b) //nolint:errcheck
	}))
	defer srv.Close()

	c := newTestClient(srv)

	// Build 60 DOIs to force two chunks (metaBatchSize = 50).
	dois := make([]string, 0, 60)
	for i := 0; i < 60; i++ {
		dois = append(dois, fmt.Sprintf("10.1000/p%d", i))
	}

	// Redirect the package base URL to the test server for the duration.
	restore := baseURL
	baseURL = srv.URL
	defer func() { baseURL = restore }()

	out, err := c.GetPaperMetadataBatch(context.Background(), dois)
	if err != nil {
		t.Fatalf("GetPaperMetadataBatch: %v", err)
	}
	if got := int(requests.Load()); got != 2 {
		t.Errorf("expected 2 chunked requests, got %d", got)
	}
	if len(out) != 60 {
		t.Errorf("expected 60 mapped records, got %d", len(out))
	}
	m, ok := out["10.1000/p7"]
	if !ok {
		t.Fatal("expected metadata for 10.1000/p7")
	}
	if m.Title != "Title for 10.1000/p7" {
		t.Errorf("unexpected title: %q", m.Title)
	}
	if m.Authors != "Doe, Jane" {
		t.Errorf("expected bracket-stripped author, got %q", m.Authors)
	}
	if m.PubYear != "2021" {
		t.Errorf("expected year 2021, got %q", m.PubYear)
	}
	if m.Venue != "Venue" {
		t.Errorf("expected bracket-stripped venue, got %q", m.Venue)
	}
}

// TestGetContextCancelledDuringBackoff verifies that a cancelled context
// interrupts the backoff sleep and returns an appropriate error.
func TestGetContextCancelledDuringBackoff(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Always return 429 with a long Retry-After.
		w.Header().Set("Retry-After", "3600")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()

	c := newTestClient(srv)

	ctx, cancel := context.WithCancel(context.Background())
	// Cancel the context shortly after the first 429 is received.
	go func() {
		time.Sleep(200 * time.Millisecond)
		cancel()
	}()

	url := srv.URL + "/index/v2/citation-count/doi:10.1000/test"
	_, err := c.get(ctx, url)
	if err == nil {
		t.Fatal("expected an error due to context cancellation, got nil")
	}
}

// TestGetReferenceDOIsNormalizesAndDedupes checks that reference DOIs come back
// lower-cased and deduplicated, and that the paper's own DOI is dropped. The
// enrichment pipeline merges these with OpenAlex's list and keys metadata on the
// result, so a mixed-case duplicate would otherwise become a phantom reference.
func TestGetReferenceDOIsNormalizesAndDedupes(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `[
			{"citing":"omid:br/061 doi:10.1000/SELF","cited":"omid:br/062 doi:10.1000/Ref-One"},
			{"citing":"omid:br/061 doi:10.1000/self","cited":"omid:br/063 doi:10.1000/ref-one"},
			{"citing":"omid:br/061 doi:10.1000/self","cited":"omid:br/064 doi:10.1000/REF-TWO"},
			{"citing":"omid:br/061 doi:10.1000/self","cited":"omid:br/065 doi:10.1000/Self"},
			{"citing":"omid:br/061 doi:10.1000/self","cited":"omid:br/066"}
		]`)
	}))
	defer srv.Close()

	baseURL = srv.URL
	c := newTestClient(srv)

	dois, err := c.GetReferenceDOIs(context.Background(), "10.1000/self")
	if err != nil {
		t.Fatalf("GetReferenceDOIs: %v", err)
	}
	want := []string{"10.1000/ref-one", "10.1000/ref-two"}
	if len(dois) != len(want) {
		t.Fatalf("got %v, want %v", dois, want)
	}
	for i := range want {
		if dois[i] != want[i] {
			t.Errorf("dois[%d] = %q, want %q", i, dois[i], want[i])
		}
	}
}

// TestGetCitingDOIsNormalizesAndDedupes is the incoming-direction counterpart.
func TestGetCitingDOIsNormalizesAndDedupes(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `[
			{"citing":"omid:br/071 doi:10.1000/Citer","cited":"omid:br/070 doi:10.1000/self"},
			{"citing":"omid:br/072 doi:10.1000/citer","cited":"omid:br/070 doi:10.1000/self"},
			{"citing":"omid:br/073 doi:10.1000/SELF","cited":"omid:br/070 doi:10.1000/self"}
		]`)
	}))
	defer srv.Close()

	baseURL = srv.URL
	c := newTestClient(srv)

	dois, err := c.GetCitingDOIs(context.Background(), "10.1000/Self")
	if err != nil {
		t.Fatalf("GetCitingDOIs: %v", err)
	}
	if len(dois) != 1 || dois[0] != "10.1000/citer" {
		t.Errorf("got %v, want [10.1000/citer]", dois)
	}
}

// TestGetCitingDOIsNewestFirst pins the order a capped caller relies on: the
// most recently published citers come first and undated ones last.
func TestGetCitingDOIsNewestFirst(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `[
			{"citing":"doi:10.1000/old","cited":"doi:10.1000/self","creation":"2012-05-01"},
			{"citing":"doi:10.1000/undated","cited":"doi:10.1000/self","creation":""},
			{"citing":"doi:10.1000/new","cited":"doi:10.1000/self","creation":"2025-02"},
			{"citing":"doi:10.1000/mid","cited":"doi:10.1000/self","creation":"2019"}
		]`)
	}))
	defer srv.Close()
	baseURL = srv.URL
	c := newTestClient(srv)

	dois, err := c.GetCitingDOIs(context.Background(), "10.1000/self")
	if err != nil {
		t.Fatalf("GetCitingDOIs: %v", err)
	}
	want := []string{"10.1000/new", "10.1000/mid", "10.1000/old", "10.1000/undated"}
	if strings.Join(dois, ",") != strings.Join(want, ",") {
		t.Errorf("got %v, want %v", dois, want)
	}
}

// TestGetRejectsOversizedResponse verifies that a body larger than the read cap
// is reported as an error rather than being truncated into an unparseable
// fragment, which would surface to the user as a bogus "invalid JSON" failure.
func TestGetRejectsOversizedResponse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte("["))
		chunk := strings.Repeat("x", 1<<20)
		for written := 0; written <= maxResponseBytes; written += len(chunk) {
			if _, err := w.Write([]byte(chunk)); err != nil {
				return
			}
		}
	}))
	defer srv.Close()

	c := newTestClient(srv)
	_, err := c.get(context.Background(), srv.URL+"/index/v2/citations/doi:10.1000/huge")
	if err == nil {
		t.Fatal("expected an error for an over-sized response")
	}
	if !strings.Contains(err.Error(), "exceeds") {
		t.Errorf("error = %v, want it to name the size cap", err)
	}
}
