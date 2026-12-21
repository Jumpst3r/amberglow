// Package opencitations provides a client for the OpenCitations REST API.
// See https://opencitations.net/api for the full API reference.
//
// The package exposes a single DefaultClient that is shared across the
// application.  Its built-in rate limiter guarantees that the service-level
// cap of 150 requests per minute is never exceeded, even when multiple
// goroutines call the API concurrently.
package opencitations

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"golang.org/x/time/rate"

	"github.com/Jumpst3r/amberglow/backend/circuitbreaker"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/netegress"
	"github.com/Jumpst3r/amberglow/backend/reqlog"
	"github.com/Jumpst3r/amberglow/backend/reqmetrics"
)

// baseURL is the OpenCitations API root. It is a var (not a const) so tests can
// point the client at an httptest server.
var baseURL = "https://api.opencitations.net"

const (
	// maxResponseBytes caps how much of a response is read. The citation list of
	// a heavily-cited paper is the largest payload the API returns, so the cap is
	// generous; a body that reaches it is reported as an error rather than
	// silently truncated into an unparseable JSON fragment.
	maxResponseBytes = 16 << 20 // 16 MB
	defaultTimeout   = 15 * time.Second

	// OpenCitations allows 150 requests per minute → 2.5 req/s.
	// A burst of 5 accommodates short bursts without exceeding the cap.
	ratePerSecond rate.Limit = 2.5
	rateBurst                = 5

	// maxRetries is the maximum number of times a request is retried after a
	// 429 Too Many Requests response before giving up.
	maxRetries = 3

	// cbThreshold / cbCooldown configure the circuit breaker that fails fast
	// when OpenCitations is consistently erroring, so the citation-refresh job
	// (which walks every document with a DOI) does not keep hammering an
	// unhealthy endpoint. After this many consecutive failed calls the breaker
	// opens for the cooldown window.
	cbThreshold = 5
	cbCooldown  = 60 * time.Second
)

// doiPattern validates the DOI format required by the OpenCitations API.
// Matches the standard DOI structure: registrant code (4-9 digits) followed by a suffix.
var doiPattern = regexp.MustCompile(`^10\.\d{4,9}/\S+`)

// Client is a thread-safe OpenCitations API client.
// Use DefaultClient unless you need a custom configuration.
type Client struct {
	http    *http.Client
	limiter *rate.Limiter
	breaker *circuitbreaker.Breaker
}

// DefaultClient is the application-wide OpenCitations client.
// Its rate limiter and circuit breaker are shared across all callers.
var DefaultClient = NewClient()

// NewClient creates a new Client with the default rate limiter (2.5 req/s, burst
// 5) and circuit breaker.
func NewClient() *Client {
	return &Client{
		http:    &http.Client{Timeout: defaultTimeout, Transport: reqmetrics.Transport("opencitations", netegress.RoundTripper())},
		limiter: rate.NewLimiter(ratePerSecond, rateBurst),
		breaker: circuitbreaker.NewNamed("opencitations", cbThreshold, cbCooldown),
	}
}

// citationCountResponse is the shape of a single entry returned by
// the /citation-count endpoint.
type citationCountResponse struct {
	Count string `json:"count"`
}

// get is a helper that rate-limits, builds a request, executes it and returns the body.
// Returns nil body and nil error for 404 responses (caller should treat as empty).
func (c *Client) get(ctx context.Context, url string) ([]byte, error) {
	return c.getWithRetry(ctx, url, 0)
}

// getWithRetry is the internal implementation of get that handles HTTP 429
// responses by honouring the Retry-After header (or falling back to
// exponential backoff) and retrying up to maxRetries times.
// maxRetryAfter is the longest Retry-After a request waits out before it
// retries.
const maxRetryAfter = 2 * time.Minute

func (c *Client) getWithRetry(ctx context.Context, url string, retries int) ([]byte, error) {
	// Fail fast while the breaker is open so we stop hammering an endpoint that
	// is consistently erroring. Checked once per call: a retry after a 429 or
	// 503 goes on with the same decision, as asking again would refuse a
	// half-open breaker's own trial call.
	if retries == 0 && !c.breaker.Allow() {
		return nil, fmt.Errorf("opencitations: circuit open, skipping request to avoid hammering upstream")
	}

	if err := c.limiter.Wait(ctx); err != nil {
		return nil, fmt.Errorf("opencitations: rate limiter: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("opencitations: build request: %w", err)
	}

	reqlog.LogRequest(ctx, http.MethodGet, url)

	resp, err := c.http.Do(req)
	if err != nil {
		c.breaker.Failure()
		return nil, fmt.Errorf("opencitations: GET %s: %w", url, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		c.breaker.Success() // a 404 is a healthy round-trip ("no record")
		return nil, nil
	}

	// Handle rate limiting: back off and retry.
	if resp.StatusCode == http.StatusTooManyRequests {
		if retries >= maxRetries {
			c.breaker.Failure()
			return nil, fmt.Errorf("opencitations: GET %s: rate limited (429), giving up after %d retries", url, maxRetries)
		}

		// Determine wait duration: prefer Retry-After header, fall back to
		// exponential backoff (10 s, 20 s, 40 s).
		wait := time.Duration(10*(1<<retries)) * time.Second
		if ra := resp.Header.Get("Retry-After"); ra != "" {
			if secs, parseErr := strconv.Atoi(ra); parseErr == nil && secs > 0 {
				wait = time.Duration(secs) * time.Second
			}
		}
		// A wait longer than maxRetryAfter is not sat out: it would hold the
		// caller (a worker shared by every account) for as long as the host
		// asked, however long that is.
		if wait > maxRetryAfter {
			c.breaker.Failure()
			io.Copy(io.Discard, resp.Body) //nolint:errcheck
			return nil, fmt.Errorf("%s: status %d, asked to wait %v; giving up", "opencitations", resp.StatusCode, wait)
		}
		logging.Ctx(ctx).Infof("opencitations: rate limited (429), waiting %v before retry (retry %d/%d)", wait, retries+1, maxRetries)

		// Drain and close the body to release the connection before sleeping.
		io.Copy(io.Discard, resp.Body) //nolint:errcheck
		resp.Body.Close()

		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("opencitations: context cancelled during rate-limit backoff: %w", ctx.Err())
		case <-time.After(wait):
		}
		return c.getWithRetry(ctx, url, retries+1)
	}

	if resp.StatusCode != http.StatusOK {
		c.breaker.Failure()
		return nil, fmt.Errorf("opencitations: GET %s: unexpected status %d", url, resp.StatusCode)
	}

	c.breaker.Success()

	// Read one byte past the cap so an over-sized response is detected rather
	// than truncated mid-JSON, which would surface as a bogus unmarshal error.
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return nil, fmt.Errorf("opencitations: read body: %w", err)
	}
	if len(body) > maxResponseBytes {
		return nil, fmt.Errorf("opencitations: GET %s: response exceeds %d bytes, refusing to parse a truncated body", url, maxResponseBytes)
	}
	return body, nil
}

// GetCitationCount returns the number of incoming citations for the given DOI.
// The DOI must match doiPattern.
// Returns 0, nil when the DOI is not found in OpenCitations.
func (c *Client) GetCitationCount(ctx context.Context, doi string) (int, error) {
	if !doiPattern.MatchString(doi) {
		return 0, fmt.Errorf("opencitations: invalid DOI format: %q", doi)
	}

	url := fmt.Sprintf("%s/index/v2/citation-count/doi:%s", baseURL, doi)
	body, err := c.get(ctx, url)
	if err != nil {
		return 0, err
	}
	if body == nil {
		return 0, nil
	}

	var result []citationCountResponse
	if err := json.Unmarshal(body, &result); err != nil {
		return 0, fmt.Errorf("opencitations: unmarshal: %w", err)
	}

	if len(result) == 0 {
		return 0, nil
	}

	count, err := strconv.Atoi(result[0].Count)
	if err != nil {
		return 0, fmt.Errorf("opencitations: parse count %q: %w", result[0].Count, err)
	}
	return count, nil
}

// citationRef is a single entry from the /index/v2/citations endpoint.
type citationRef struct {
	Citing string `json:"citing"`
	Cited  string `json:"cited"`
	// Creation is the citing paper's publication date ("2024-03-01",
	// "2024-03" or "2024"), "" when OpenCitations does not know it.
	Creation string `json:"creation"`
}

// extractDOI parses a DOI from an OpenCitations identifier string such as
// "omid:br/06012674382 doi:10.1109/trustcom63139.2024.00032". The DOI is
// lower-cased: DOIs are case-insensitive, and callers dedupe citation lists and
// key metadata maps on the returned value, so a mixed-case record must not
// masquerade as a second paper.
func extractDOI(identifier string) string {
	for _, part := range strings.Fields(identifier) {
		if strings.HasPrefix(part, "doi:") {
			return strings.ToLower(strings.TrimPrefix(part, "doi:"))
		}
	}
	return ""
}

// GetCitingDOIs returns the DOIs of all papers that cite the given DOI, newest
// publication first (undated citers last), so a caller that keeps only the
// first n keeps the most recent work. Returns an empty slice (and nil error)
// when the DOI is not found.
func (c *Client) GetCitingDOIs(ctx context.Context, doi string) ([]string, error) {
	if !doiPattern.MatchString(doi) {
		return nil, fmt.Errorf("opencitations: invalid DOI format: %q", doi)
	}

	url := fmt.Sprintf("%s/index/v2/citations/doi:%s", baseURL, doi)
	body, err := c.get(ctx, url)
	if err != nil {
		return nil, err
	}
	if body == nil {
		return nil, nil
	}

	var refs []citationRef
	if err := json.Unmarshal(body, &refs); err != nil {
		return nil, fmt.Errorf("opencitations: unmarshal citations: %w", err)
	}

	// ISO dates of any precision compare correctly as strings, and "" sorts
	// last under a descending order.
	sort.SliceStable(refs, func(i, j int) bool { return refs[i].Creation > refs[j].Creation })

	self := strings.ToLower(doi)
	seen := make(map[string]bool)
	var dois []string
	for _, r := range refs {
		d := extractDOI(r.Citing)
		if d == "" || d == self || seen[d] {
			continue
		}
		seen[d] = true
		dois = append(dois, d)
	}
	return dois, nil
}

// GetReferenceDOIs returns the DOIs of all papers referenced by the given DOI
// (outgoing references). Returns an empty slice (and nil error) when the DOI
// is not found.
func (c *Client) GetReferenceDOIs(ctx context.Context, doi string) ([]string, error) {
	if !doiPattern.MatchString(doi) {
		return nil, fmt.Errorf("opencitations: invalid DOI format: %q", doi)
	}

	url := fmt.Sprintf("%s/index/v2/references/doi:%s", baseURL, doi)
	body, err := c.get(ctx, url)
	if err != nil {
		return nil, err
	}
	if body == nil {
		return nil, nil
	}

	var refs []citationRef
	if err := json.Unmarshal(body, &refs); err != nil {
		return nil, fmt.Errorf("opencitations: unmarshal references: %w", err)
	}

	self := strings.ToLower(doi)
	seen := make(map[string]bool)
	var dois []string
	for _, r := range refs {
		d := extractDOI(r.Cited)
		if d == "" || d == self || seen[d] {
			continue
		}
		seen[d] = true
		dois = append(dois, d)
	}
	return dois, nil
}

// PaperMetadata holds the bibliographic fields returned by the OpenCitations
// Meta v1 /metadata endpoint.
type PaperMetadata struct {
	DOI     string
	Title   string
	Authors string
	PubYear string
	Venue   string
}

// bracketExpr matches any [...] suffix including its preceding space.
var bracketExpr = regexp.MustCompile(`\s*\[[^\]]*\]`)

// stripBrackets removes all [...] annotations from an OpenCitations metadata string.
func stripBrackets(s string) string {
	return strings.TrimSpace(bracketExpr.ReplaceAllString(s, ""))
}

// metaResponse is the shape returned by the OpenCitations Meta /metadata endpoint.
type metaResponse struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Author    string `json:"author"`
	PubDate   string `json:"pub_date"`
	Venue     string `json:"venue"`
	Volume    string `json:"volume"`
	Issue     string `json:"issue"`
	Page      string `json:"page"`
	Publisher string `json:"publisher"`
	Type      string `json:"type"`
}

// toPaperMetadata converts a raw Meta response into a PaperMetadata, cleaning
// the author list and reducing the publication date to a four-digit year.
func toPaperMetadata(r metaResponse, doi string) *PaperMetadata {
	pubYear := r.PubDate
	if len(pubYear) > 4 {
		pubYear = pubYear[:4]
	}
	return &PaperMetadata{
		DOI:     doi,
		Title:   stripBrackets(r.Title),
		Authors: cleanAuthors(r.Author),
		PubYear: pubYear,
		Venue:   stripBrackets(r.Venue),
	}
}

// doisFromID extracts the lower-cased DOIs embedded in a Meta `id` field, which
// is a space-separated list of identifiers such as
// "doi:10.1/x omid:br/06... openalex:W123". A work can carry several DOIs.
func doisFromID(id string) []string {
	var out []string
	for _, tok := range strings.Fields(id) {
		if strings.HasPrefix(tok, "doi:") {
			out = append(out, strings.ToLower(strings.TrimPrefix(tok, "doi:")))
		}
	}
	return out
}

// GetPaperMetadata fetches bibliographic metadata for the given DOI from the
// OpenCitations Meta API.  Returns nil, nil when the DOI is not found.
func (c *Client) GetPaperMetadata(ctx context.Context, doi string) (*PaperMetadata, error) {
	if !doiPattern.MatchString(doi) {
		return nil, fmt.Errorf("opencitations: invalid DOI format: %q", doi)
	}

	url := fmt.Sprintf("%s/meta/v1/metadata/doi:%s", baseURL, doi)
	body, err := c.get(ctx, url)
	if err != nil {
		return nil, err
	}
	if body == nil {
		return nil, nil
	}

	var results []metaResponse
	if err := json.Unmarshal(body, &results); err != nil {
		return nil, fmt.Errorf("opencitations: unmarshal metadata: %w", err)
	}
	if len(results) == 0 {
		return nil, nil
	}

	return toPaperMetadata(results[0], doi), nil
}

// metaBatchSize is the number of DOIs requested per Meta API call. The Meta
// endpoint accepts multiple identifiers separated by "__"; batching keeps the
// request count (and thus rate-limiter pressure) bounded even for papers with
// thousands of citers.
const metaBatchSize = 50

// GetPaperMetadataBatch fetches bibliographic metadata for many DOIs at once,
// joining up to metaBatchSize identifiers per request. Results are keyed by the
// lower-cased DOI; DOIs the API has no record for are simply absent from the
// map. Invalid DOIs are skipped. A partial map is returned alongside any error
// so callers can still use whatever was fetched before the failure.
func (c *Client) GetPaperMetadataBatch(ctx context.Context, dois []string) (map[string]*PaperMetadata, error) {
	out := make(map[string]*PaperMetadata, len(dois))

	valid := make([]string, 0, len(dois))
	for _, d := range dois {
		if doiPattern.MatchString(d) {
			valid = append(valid, d)
		}
	}

	for start := 0; start < len(valid); start += metaBatchSize {
		end := start + metaBatchSize
		if end > len(valid) {
			end = len(valid)
		}
		batch := valid[start:end]

		parts := make([]string, len(batch))
		for i, d := range batch {
			parts[i] = "doi:" + d
		}
		url := fmt.Sprintf("%s/meta/v1/metadata/%s", baseURL, strings.Join(parts, "__"))

		body, err := c.get(ctx, url)
		if err != nil {
			return out, err
		}
		if body == nil {
			continue
		}

		var results []metaResponse
		if err := json.Unmarshal(body, &results); err != nil {
			return out, fmt.Errorf("opencitations: unmarshal metadata batch: %w", err)
		}

		// Match each result back to its requested DOI via the `id` field, which
		// lists every identifier the work carries.
		for i := range results {
			r := results[i]
			for _, doi := range doisFromID(r.ID) {
				out[doi] = toPaperMetadata(r, doi)
			}
		}
	}

	return out, nil
}

// cleanAuthors strips bracket annotations and returns a semicolon-separated
// list of author names.
func cleanAuthors(raw string) string {
	parts := strings.Split(raw, ";")
	cleaned := make([]string, 0, len(parts))
	for _, p := range parts {
		n := stripBrackets(strings.TrimSpace(p))
		if n != "" {
			cleaned = append(cleaned, n)
		}
	}
	return strings.Join(cleaned, "; ")
}
