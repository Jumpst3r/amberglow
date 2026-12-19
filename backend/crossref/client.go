// Package crossref provides a client for the Crossref REST API.
// See https://www.crossref.org/documentation/retrieve-metadata/rest-api/
// and the tips page for polite-pool requirements.
//
// All callers should use DefaultClient, whose rate limiter and User-Agent
// (with mailto) are shared process-wide so we stay inside the Crossref
// polite pool.
package crossref

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"golang.org/x/time/rate"

	"github.com/Jumpst3r/amberglow/backend/circuitbreaker"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/netegress"
	"github.com/Jumpst3r/amberglow/backend/reqmetrics"
)

const (
	baseURL          = "https://api.crossref.org"
	maxResponseBytes = 4 << 20
	defaultTimeout   = 15 * time.Second

	// Initial polite-pool budget. Crossref returns the authoritative limit
	// via X-Rate-Limit-Limit / X-Rate-Limit-Interval headers; we adjust the
	// limiter dynamically once we see them. 20/s is a conservative start.
	ratePerSecond rate.Limit = 20
	rateBurst                = 5

	maxRetries = 3

	// cbThreshold / cbCooldown configure the circuit breaker that fails fast
	// when Crossref is consistently erroring, so author-discovery lookups stop
	// hammering an unhealthy endpoint. After this many consecutive failed calls
	// the breaker opens for the cooldown window.
	cbThreshold = 5
	cbCooldown  = 60 * time.Second

	// selectFields keeps payloads small per the Crossref tips page.
	selectFields = "DOI,title,author,issued,container-title,type"
)

// userAgent identifies this deployment to Crossref. With a mailto (from
// CONTACT_EMAIL) requests go to the polite pool; without one they still work,
// in the public pool, under tighter rate limits.
func userAgent() string {
	if email := strings.TrimSpace(os.Getenv("CONTACT_EMAIL")); email != "" {
		return "Amberglow/1.0 (mailto:" + email + ")"
	}
	return "Amberglow/1.0"
}

// Client is a thread-safe Crossref API client.
type Client struct {
	http    *http.Client
	limiter *rate.Limiter
	breaker *circuitbreaker.Breaker
	mu      sync.Mutex
	curRate rate.Limit
}

// DefaultClient is the application-wide Crossref client.
var DefaultClient = NewClient()

func NewClient() *Client {
	return &Client{
		http:    &http.Client{Timeout: defaultTimeout, Transport: reqmetrics.Transport("crossref", netegress.RoundTripper())},
		limiter: rate.NewLimiter(ratePerSecond, rateBurst),
		breaker: circuitbreaker.NewNamed("crossref", cbThreshold, cbCooldown),
		curRate: ratePerSecond,
	}
}

// applyRateHeaders updates the limiter to honor Crossref's advertised budget.
// Crossref documents this contract at:
// https://www.crossref.org/documentation/retrieve-metadata/rest-api/access-and-authentication/
func (c *Client) applyRateHeaders(h http.Header) {
	limitStr := h.Get("X-Rate-Limit-Limit")
	intervalStr := h.Get("X-Rate-Limit-Interval")
	if limitStr == "" || intervalStr == "" {
		return
	}
	limit, err := strconv.Atoi(limitStr)
	if err != nil || limit <= 0 {
		return
	}
	intervalStr = strings.TrimSpace(intervalStr)
	// Interval is typically reported as "1s" but be lenient.
	if !strings.ContainsAny(intervalStr, "smh") {
		intervalStr += "s"
	}
	interval, err := time.ParseDuration(intervalStr)
	if err != nil || interval <= 0 {
		return
	}
	newRate := rate.Limit(float64(limit) / interval.Seconds())
	c.mu.Lock()
	defer c.mu.Unlock()
	if newRate == c.curRate {
		return
	}
	c.curRate = newRate
	c.limiter.SetLimit(newRate)
	burst := limit
	if burst < 1 {
		burst = 1
	}
	c.limiter.SetBurst(burst)
}

func (c *Client) get(ctx context.Context, u string) ([]byte, error) {
	return c.getWithRetry(ctx, u, 0)
}

// maxRetryAfter is the longest Retry-After a request waits out before it
// retries.
const maxRetryAfter = 2 * time.Minute

func (c *Client) getWithRetry(ctx context.Context, u string, retries int) ([]byte, error) {
	// Fail fast while the breaker is open so we stop hammering an endpoint that
	// is consistently erroring. Checked once per call: a retry after a 429 or
	// 503 goes on with the same decision, as asking again would refuse a
	// half-open breaker's own trial call.
	if retries == 0 && !c.breaker.Allow() {
		return nil, fmt.Errorf("crossref: circuit open, skipping request to avoid hammering upstream")
	}

	if err := c.limiter.Wait(ctx); err != nil {
		return nil, fmt.Errorf("crossref: rate limiter: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, fmt.Errorf("crossref: build request: %w", err)
	}
	req.Header.Set("User-Agent", userAgent())
	req.Header.Set("Accept", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		c.breaker.Failure()
		return nil, fmt.Errorf("crossref: GET %s: %w", u, err)
	}
	defer resp.Body.Close()

	c.applyRateHeaders(resp.Header)

	if resp.StatusCode == http.StatusNotFound {
		c.breaker.Success() // a 404 is a healthy round-trip ("no record")
		return nil, nil
	}

	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable {
		if retries >= maxRetries {
			c.breaker.Failure()
			return nil, fmt.Errorf("crossref: GET %s: status %d, giving up after %d retries", u, resp.StatusCode, maxRetries)
		}
		wait := time.Duration(2*(1<<retries)) * time.Second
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
			return nil, fmt.Errorf("%s: status %d, asked to wait %v; giving up", "crossref", resp.StatusCode, wait)
		}
		logging.Ctx(ctx).Infof("crossref: status %d, waiting %v before retry (%d/%d)", resp.StatusCode, wait, retries+1, maxRetries)
		io.Copy(io.Discard, resp.Body) //nolint:errcheck
		resp.Body.Close()
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("crossref: context cancelled during backoff: %w", ctx.Err())
		case <-time.After(wait):
		}
		return c.getWithRetry(ctx, u, retries+1)
	}

	if resp.StatusCode != http.StatusOK {
		// The breaker is shared by every account's lookups, and the DOIs in
		// them are whatever users typed. A refusal of the request itself (400,
		// 410, 414, 422 …) is a healthy round-trip like the 404 above, or one
		// user's odd DOIs would open it and stop everyone's lookups. Server
		// errors and refusals of us (401, 403) still count against Crossref.
		if requestRefused(resp.StatusCode) {
			c.breaker.Success()
		} else {
			c.breaker.Failure()
		}
		return nil, fmt.Errorf("crossref: GET %s: unexpected status %d", u, resp.StatusCode)
	}

	c.breaker.Success()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return nil, fmt.Errorf("crossref: read body: %w", err)
	}
	return body, nil
}

// Name is one creator of a work, with the parts Crossref reports kept apart.
//
// Crossref returns "given" and "family" separately, and reports an organisation
// under "name" instead of either. Flattening all three into one display string
// throws away the only reliable split we get: re-deriving it later means
// guessing where a surname starts, and guessing wrong on every name that is not
// two words long.
type Name struct {
	Given   string `json:"given,omitempty"`
	Family  string `json:"family,omitempty"`
	Literal string `json:"literal,omitempty"`
}

// Display renders the name as one string — the flattened form Authors carries.
func (n Name) Display() string {
	if n.Literal != "" {
		return n.Literal
	}
	return strings.TrimSpace(strings.TrimSpace(n.Given) + " " + strings.TrimSpace(n.Family))
}

// Work is a normalized Crossref work record.
type Work struct {
	DOI   string `json:"doi"`
	Title string `json:"title"`
	// Authors are the flattened display names, in Creators' order.
	Authors []string `json:"authors"`
	// Creators are the same names with given/family/organisation kept apart, for
	// callers that store structured creators rather than a display string.
	Creators []Name `json:"creators,omitempty"`
	Year     int    `json:"year"`
	Venue    string `json:"venue"`
	Type     string `json:"type"`
	// Score is Crossref's relevance score for a query, 0 outside a search.
	// It only orders one result list; it is not comparable across queries.
	Score float64 `json:"score,omitempty"`
}

type rawAuthor struct {
	Given  string `json:"given"`
	Family string `json:"family"`
	Name   string `json:"name"`
}

type rawIssued struct {
	DateParts [][]int `json:"date-parts"`
}

type rawWork struct {
	DOI            string      `json:"DOI"`
	Title          []string    `json:"title"`
	Author         []rawAuthor `json:"author"`
	Issued         rawIssued   `json:"issued"`
	ContainerTitle []string    `json:"container-title"`
	Type           string      `json:"type"`
	Score          float64     `json:"score"`
}

type worksResponse struct {
	Message struct {
		TotalResults int       `json:"total-results"`
		Items        []rawWork `json:"items"`
	} `json:"message"`
}

// toName maps a raw Crossref author onto Name. An organisation arrives under
// "name" with neither given nor family, and is carried as a literal so nothing
// downstream tries to read a surname out of it.
func toName(a rawAuthor) Name {
	given, family := strings.TrimSpace(a.Given), strings.TrimSpace(a.Family)
	if given == "" && family == "" {
		return Name{Literal: strings.TrimSpace(a.Name)}
	}
	return Name{Given: given, Family: family}
}

func (rw rawWork) normalize() Work {
	w := Work{DOI: rw.DOI, Type: rw.Type, Score: rw.Score}
	if len(rw.Title) > 0 {
		w.Title = rw.Title[0]
	}
	if len(rw.ContainerTitle) > 0 {
		w.Venue = rw.ContainerTitle[0]
	}
	if len(rw.Issued.DateParts) > 0 && len(rw.Issued.DateParts[0]) > 0 {
		w.Year = rw.Issued.DateParts[0][0]
	}
	for _, a := range rw.Author {
		n := toName(a)
		if n.Display() == "" {
			continue
		}
		w.Authors = append(w.Authors, n.Display())
		w.Creators = append(w.Creators, n)
	}
	return w
}

// SearchByAuthor returns works whose author field matches the query string.
// offset/rows control pagination; rows is clamped to [1, 100].
// Returns (items, totalResults, error).
func (c *Client) SearchByAuthor(ctx context.Context, author string, offset, rows int) ([]Work, int, error) {
	author = strings.TrimSpace(author)
	if author == "" {
		return nil, 0, fmt.Errorf("crossref: empty author query")
	}
	if rows <= 0 {
		rows = 20
	}
	if rows > 100 {
		rows = 100
	}
	if offset < 0 {
		offset = 0
	}

	q := url.Values{}
	q.Set("query.author", author)
	q.Set("rows", strconv.Itoa(rows))
	q.Set("offset", strconv.Itoa(offset))
	q.Set("select", selectFields)

	u := baseURL + "/works?" + q.Encode()
	body, err := c.get(ctx, u)
	if err != nil {
		return nil, 0, err
	}
	if body == nil {
		return nil, 0, nil
	}

	var parsed worksResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, 0, fmt.Errorf("crossref: unmarshal: %w", err)
	}

	items := make([]Work, 0, len(parsed.Message.Items))
	for _, rw := range parsed.Message.Items {
		items = append(items, rw.normalize())
	}
	return items, parsed.Message.TotalResults, nil
}

// SearchBibliographic returns the works whose bibliographic metadata best
// matches a free-text citation, best first.
//
// It is Crossref's reference-matching query: query.bibliographic searches only
// titles, authors, ISSNs and years, and Crossref's own guidance is to send it
// alone, with no filters or facets, because those make the match slower and
// less accurate. The default sort for a query is relevance, so the first item
// is Crossref's best guess; callers still have to verify it, since a query
// always returns something.
func (c *Client) SearchBibliographic(ctx context.Context, citation string, rows int) ([]Work, error) {
	citation = strings.TrimSpace(citation)
	if citation == "" {
		return nil, fmt.Errorf("crossref: empty bibliographic query")
	}
	if rows <= 0 || rows > 20 {
		rows = 5
	}

	q := url.Values{}
	q.Set("query.bibliographic", citation)
	q.Set("rows", strconv.Itoa(rows))
	q.Set("select", selectFields+",score")

	body, err := c.get(ctx, baseURL+"/works?"+q.Encode())
	if err != nil {
		return nil, err
	}
	if body == nil {
		return nil, nil
	}
	var parsed worksResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("crossref: unmarshal: %w", err)
	}
	items := make([]Work, 0, len(parsed.Message.Items))
	for _, rw := range parsed.Message.Items {
		items = append(items, rw.normalize())
	}
	return items, nil
}

// requestRefused reports whether status is Crossref refusing the request
// itself, not failing or refusing us.
func requestRefused(status int) bool {
	return status >= 400 && status < 500 &&
		status != http.StatusUnauthorized && status != http.StatusForbidden &&
		status != http.StatusTooManyRequests
}

// maxDOIBytes bounds a DOI sent to Crossref; registered DOIs are far shorter.
const maxDOIBytes = 300

// plausibleDOI reports whether doi has a DOI's shape (10.<registrant>/<suffix>,
// no spaces or control characters, of a bounded length), so a lookup that
// cannot succeed is not sent at all.
func plausibleDOI(doi string) bool {
	if len(doi) > maxDOIBytes || !strings.HasPrefix(doi, "10.") {
		return false
	}
	slash := strings.IndexByte(doi, '/')
	if slash <= len("10.") || slash == len(doi)-1 {
		return false
	}
	for _, r := range doi {
		if r <= ' ' || r == 0x7f || unicode.IsSpace(r) || unicode.IsControl(r) {
			return false
		}
	}
	return true
}
