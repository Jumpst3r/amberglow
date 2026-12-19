// Package openalex provides a thin client for the OpenAlex REST API. It serves
// two jobs: enriching Crossref author-discovery results with the metadata
// Crossref returns only sparsely (abstracts, global citation counts, research
// topics, an open-access PDF URL), and supplying both directions of the citation
// graph — the works a paper references and the works citing it — which the
// enrichment pipeline merges with the same data from OpenCitations.
//
// OpenAlex retired its anonymous "polite pool" in favour of API keys, so all
// requests carry the key from the OPENALEX_API_KEY environment variable when it
// is set (requests still succeed without one, just under tighter throttling).
// A single DefaultClient with a shared rate limiter keeps the whole process
// inside OpenAlex's published limits (10 requests/second, 100k/day); batching
// up to enrichBatchSize DOIs per call keeps the daily count negligible.
//
// See https://docs.openalex.org/ for the API reference.
package openalex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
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

// baseURL is the OpenAlex API root. It is a var (not a const) so tests can
// point the client at an httptest server.
var baseURL = "https://api.openalex.org"

const (
	maxResponseBytes = 8 << 20 // 8 MB (a page of abstracts can be sizeable)
	defaultTimeout   = 15 * time.Second

	// OpenAlex permits up to 10 requests/second. The shared limiter keeps us
	// within that cap across all callers; a small burst absorbs brief spikes.
	ratePerSecond rate.Limit = 10
	rateBurst                = 5

	maxRetries = 3

	// cbThreshold / cbCooldown configure the circuit breaker that fails fast
	// when OpenAlex is consistently erroring, so a batch job (or many discovery
	// clicks) does not keep hammering an unhealthy endpoint. After this many
	// consecutive failed calls the breaker opens for the cooldown window.
	cbThreshold = 5
	cbCooldown  = 60 * time.Second

	// enrichBatchSize is the number of DOIs requested per call. OpenAlex accepts
	// an OR filter of up to 50 values (doi:a|b|...), so one author-page (20
	// rows) is always served by a single request.
	enrichBatchSize = 50

	// citingPageSize is the page size used when listing the works that cite a
	// given paper. 200 is OpenAlex's documented per_page maximum.
	citingPageSize = 200

	// maxCitingWorks is a hard ceiling on how many citing works GetCitingWorks
	// will return regardless of the caller's limit, so a paper with tens of
	// thousands of citers cannot page indefinitely.
	maxCitingWorks = 500

	// maxReferencedWorks is the same ceiling for the outgoing direction. Whole
	// reference lists are far shorter than citation lists, but a survey can
	// still cite several hundred works.
	maxReferencedWorks = 500

	// relatedSelectFields is the projection used for both directions of the
	// citation graph: enough to fill a reference or citing-paper row without
	// pulling abstracts and topics for hundreds of works.
	relatedSelectFields = "id,doi,title,publication_year,authorships,primary_location,cited_by_count"

	// selectFields keeps payloads lean per OpenAlex's guidance. It also carries
	// the core bibliographic fields (title, authorships, year, venue) so a single
	// enrichment call can both fill a discovery detail pane and repair citing
	// papers whose title OpenCitations never supplied.
	selectFields = "doi,title,authorships,publication_year,primary_location,cited_by_count,abstract_inverted_index,topics,open_access"
)

// doiPattern validates the bare DOI form (no scheme/prefix) before it is sent.
var doiPattern = regexp.MustCompile(`^10\.\d{4,9}/\S+`)

// Client is a thread-safe OpenAlex API client. Use DefaultClient unless you
// need a custom configuration.
type Client struct {
	http    *http.Client
	limiter *rate.Limiter
	breaker *circuitbreaker.Breaker
}

// DefaultClient is the application-wide OpenAlex client; its rate limiter and
// circuit breaker are shared across all callers.
var DefaultClient = NewClient()

// NewClient creates a Client with the default rate limiter (10 req/s, burst 5)
// and circuit breaker.
func NewClient() *Client {
	return &Client{
		http:    &http.Client{Timeout: defaultTimeout, Transport: reqmetrics.Transport("openalex", netegress.RoundTripper())},
		limiter: rate.NewLimiter(ratePerSecond, rateBurst),
		breaker: circuitbreaker.NewNamed("openalex", cbThreshold, cbCooldown),
	}
}

// Work holds the enrichment fields OpenAlex supplies for a single paper.
type Work struct {
	DOI          string   // bare, lower-cased DOI (e.g. "10.1145/3065386")
	Title        string   // paper title ("" when absent)
	Authors      string   // "; "-separated author display names ("" when absent)
	PubYear      string   // four-digit publication year ("" when unknown)
	Venue        string   // primary source/journal display name ("" when unknown)
	Abstract     string   // reconstructed plain-text abstract ("" when absent)
	CitedByCount int      // global citation count
	VenueType    string   // primary source type: "journal", "conference", "repository", ... ("" when unknown)
	Topics       []string // up to three topic display names, most relevant first
	OAURL        string   // open-access full-text URL ("" when none)
}

// withAuth appends the API key as a query parameter when one is configured.
// The key is added here, immediately before the request, so the keyless URL can
// be used in logs and error messages without leaking the secret.
func withAuth(u string) string {
	key := strings.TrimSpace(os.Getenv("OPENALEX_API_KEY"))
	if key == "" {
		return u
	}
	sep := "&"
	if !strings.Contains(u, "?") {
		sep = "?"
	}
	return u + sep + "api_key=" + url.QueryEscape(key)
}

// get rate-limits, executes the request and returns the body. Returns a nil
// body (and nil error) for 404 so callers can treat it as "no record".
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
		return nil, fmt.Errorf("openalex: circuit open, skipping request to avoid hammering upstream")
	}

	if err := c.limiter.Wait(ctx); err != nil {
		return nil, fmt.Errorf("openalex: rate limiter: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, withAuth(u), nil)
	if err != nil {
		return nil, fmt.Errorf("openalex: build request: %w", err)
	}
	req.Header.Set("Accept", "application/json")

	// Log the URL without the api_key that withAuth appends, to avoid leaking it.
	reqlog.LogRequest(ctx, http.MethodGet, u)

	resp, err := c.http.Do(req)
	if err != nil {
		c.breaker.Failure()
		// The *url.Error names the URL it was given, api_key and all: keep
		// only what went wrong.
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return nil, fmt.Errorf("openalex: GET %s: %w", u, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		c.breaker.Success() // a 404 is a healthy round-trip ("no record")
		return nil, nil
	}

	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable {
		if retries >= maxRetries {
			c.breaker.Failure()
			return nil, fmt.Errorf("openalex: GET %s: status %d, giving up after %d retries", u, resp.StatusCode, maxRetries)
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
			return nil, fmt.Errorf("%s: status %d, asked to wait %v; giving up", "openalex", resp.StatusCode, wait)
		}
		logging.Ctx(ctx).Infof("openalex: status %d, waiting %v before retry (%d/%d)", resp.StatusCode, wait, retries+1, maxRetries)
		io.Copy(io.Discard, resp.Body) //nolint:errcheck
		resp.Body.Close()
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("openalex: context cancelled during backoff: %w", ctx.Err())
		case <-time.After(wait):
		}
		return c.getWithRetry(ctx, u, retries+1)
	}

	if resp.StatusCode != http.StatusOK {
		c.breaker.Failure()
		return nil, fmt.Errorf("openalex: GET %s: unexpected status %d", u, resp.StatusCode)
	}

	c.breaker.Success()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return nil, fmt.Errorf("openalex: read body: %w", err)
	}
	return body, nil
}

type rawWork struct {
	DOI             string `json:"doi"`
	Title           string `json:"title"`
	PublicationYear int    `json:"publication_year"`
	Authorships     []struct {
		Author struct {
			ID          string `json:"id"`
			DisplayName string `json:"display_name"`
		} `json:"author"`
	} `json:"authorships"`
	PrimaryLocation struct {
		Source struct {
			DisplayName string `json:"display_name"`
			Type        string `json:"type"`
		} `json:"source"`
	} `json:"primary_location"`
	CitedByCount          int              `json:"cited_by_count"`
	AbstractInvertedIndex map[string][]int `json:"abstract_inverted_index"`
	Topics                []struct {
		DisplayName string `json:"display_name"`
	} `json:"topics"`
	OpenAccess struct {
		OAURL string `json:"oa_url"`
	} `json:"open_access"`
}

type worksResponse struct {
	Results []rawWork `json:"results"`
}

// normalizeDOI strips any scheme/prefix and lower-cases a DOI so OpenAlex's
// URL-form DOIs ("https://doi.org/10.X") and Crossref's bare DOIs key alike.
func normalizeDOI(s string) string {
	s = strings.TrimSpace(s)
	for _, p := range []string{"https://doi.org/", "http://doi.org/", "https://dx.doi.org/", "doi:"} {
		if strings.HasPrefix(strings.ToLower(s), p) {
			s = s[len(p):]
			break
		}
	}
	return strings.ToLower(strings.TrimSpace(s))
}

// reconstructAbstract rebuilds plain text from OpenAlex's inverted index, which
// maps each token to the positions at which it appears. OpenAlex distributes
// abstracts in this form for licensing reasons.
func reconstructAbstract(inv map[string][]int) string {
	if len(inv) == 0 {
		return ""
	}
	maxPos := -1
	for _, positions := range inv {
		for _, p := range positions {
			if p > maxPos {
				maxPos = p
			}
		}
	}
	if maxPos < 0 || maxPos > 100_000 { // guard against absurd indices
		return ""
	}
	words := make([]string, maxPos+1)
	for word, positions := range inv {
		for _, p := range positions {
			if p >= 0 && p <= maxPos {
				words[p] = word
			}
		}
	}
	// Drop any empty slots left by gaps in the index, then join.
	out := words[:0]
	for _, w := range words {
		if w != "" {
			out = append(out, w)
		}
	}
	return strings.Join(out, " ")
}

// EnrichByDOIs fetches OpenAlex metadata for the given DOIs, batching up to
// enrichBatchSize per request. Results are keyed by the bare, lower-cased DOI;
// DOIs OpenAlex has no record for are simply absent from the map. Invalid DOIs
// are skipped. A partial map is returned alongside any error so callers can
// still use whatever was fetched before a failure.
func (c *Client) EnrichByDOIs(ctx context.Context, dois []string) (map[string]Work, error) {
	out := make(map[string]Work, len(dois))

	seen := make(map[string]bool, len(dois))
	valid := make([]string, 0, len(dois))
	for _, d := range dois {
		nd := normalizeDOI(d)
		if nd == "" || seen[nd] || !doiPattern.MatchString(nd) {
			continue
		}
		seen[nd] = true
		valid = append(valid, nd)
	}
	if len(valid) == 0 {
		return out, nil
	}

	for start := 0; start < len(valid); start += enrichBatchSize {
		end := min(start+enrichBatchSize, len(valid))
		batch := valid[start:end]

		q := url.Values{}
		q.Set("filter", "doi:"+strings.Join(batch, "|"))
		q.Set("select", selectFields)
		q.Set("per_page", strconv.Itoa(len(batch)))
		u := baseURL + "/works?" + q.Encode()

		body, err := c.get(ctx, u)
		if err != nil {
			return out, err
		}
		if body == nil {
			continue
		}

		var parsed worksResponse
		if err := json.Unmarshal(body, &parsed); err != nil {
			return out, fmt.Errorf("openalex: unmarshal: %w", err)
		}

		for i := range parsed.Results {
			rw := parsed.Results[i]
			doi := normalizeDOI(rw.DOI)
			if doi == "" {
				continue
			}
			topics := make([]string, 0, 3)
			for _, t := range rw.Topics {
				if t.DisplayName == "" {
					continue
				}
				topics = append(topics, t.DisplayName)
				if len(topics) == 3 {
					break
				}
			}
			names := make([]string, 0, len(rw.Authorships))
			for _, a := range rw.Authorships {
				if n := strings.TrimSpace(a.Author.DisplayName); n != "" {
					names = append(names, n)
				}
			}
			year := ""
			if rw.PublicationYear > 0 {
				year = strconv.Itoa(rw.PublicationYear)
			}
			out[doi] = Work{
				DOI:          doi,
				Title:        strings.TrimSpace(rw.Title),
				Authors:      strings.Join(names, "; "),
				PubYear:      year,
				Venue:        strings.TrimSpace(rw.PrimaryLocation.Source.DisplayName),
				Abstract:     reconstructAbstract(rw.AbstractInvertedIndex),
				CitedByCount: rw.CitedByCount,
				VenueType:    strings.TrimSpace(rw.PrimaryLocation.Source.Type),
				Topics:       topics,
				OAURL:        rw.OpenAccess.OAURL,
			}
		}
	}

	return out, nil
}

// Impact is the slice of a work's record that says how it stands in the field:
// its global citation count and the kind of venue it appeared in.
type Impact struct {
	CitedByCount int
	VenueType    string // "journal", "conference", "repository", ... ("" when unknown)
}

// impactSelectFields is the lean projection behind ImpactByDOIs. Leaving out
// the abstract keeps a 50-DOI page to a few kilobytes.
const impactSelectFields = "doi,cited_by_count,primary_location"

// ImpactByDOIs looks up the global citation count and venue type of each DOI,
// batched enrichBatchSize per request: ceil(len(dois)/50) calls. DOIs OpenAlex
// does not know are absent from the result. Results gathered before an error
// are returned alongside it.
func (c *Client) ImpactByDOIs(ctx context.Context, dois []string) (map[string]Impact, error) {
	out := make(map[string]Impact, len(dois))
	seen := make(map[string]bool, len(dois))
	valid := make([]string, 0, len(dois))
	for _, d := range dois {
		nd := normalizeDOI(d)
		if nd == "" || seen[nd] || !doiPattern.MatchString(nd) {
			continue
		}
		seen[nd] = true
		valid = append(valid, nd)
	}
	for start := 0; start < len(valid); start += enrichBatchSize {
		batch := valid[start:min(start+enrichBatchSize, len(valid))]
		q := url.Values{}
		q.Set("filter", "doi:"+strings.Join(batch, "|"))
		q.Set("select", impactSelectFields)
		q.Set("per_page", strconv.Itoa(len(batch)))
		body, err := c.get(ctx, baseURL+"/works?"+q.Encode())
		if err != nil {
			return out, err
		}
		if body == nil {
			continue
		}
		var parsed worksResponse
		if err := json.Unmarshal(body, &parsed); err != nil {
			return out, fmt.Errorf("openalex: unmarshal impact: %w", err)
		}
		for _, rw := range parsed.Results {
			if doi := normalizeDOI(rw.DOI); doi != "" {
				out[doi] = Impact{
					CitedByCount: rw.CitedByCount,
					VenueType:    strings.TrimSpace(rw.PrimaryLocation.Source.Type),
				}
			}
		}
	}
	return out, nil
}

// ── Related works (both sides of a citation edge) ───────────────────────────
//
// The two directions are reached differently. Incoming citations are a filter on
// the /works listing (cites:<id>), so they page. Outgoing references are not a
// filter at all: they are the work's own referenced_works array, a list of bare
// OpenAlex IDs, which then has to be resolved to bibliographic records in a
// second, batched call.
// See https://docs.openalex.org/api-entities/works/filter-works.

// WorkRef is the compact bibliographic record OpenAlex returns for a work on
// either side of a citation edge: a paper that cites the target, or one the
// target references. It mirrors the fields the citing-papers cache and the
// references table store, so callers can map it straight into a row.
type WorkRef struct {
	// ID is the bare OpenAlex work ID ("W2741809807"), "" when not selected.
	ID      string
	DOI     string // bare, lower-cased DOI ("" when the work has none)
	Title   string
	Authors string // "; "-separated display names
	PubYear string // four-digit year ("" when unknown)
	Venue   string // source/journal display name ("" when unknown)
	// VenueType is the OpenAlex source type of the primary location
	// ("journal", "conference", "repository", ...; "" when unknown).
	VenueType string
	// CitedByCount is the work's own global citation count. HasCitedBy is
	// false when the response did not carry one, so callers can tell an
	// unknown count from a genuine 0.
	CitedByCount int
	HasCitedBy   bool
}

// CitingWork is the name the cited-by call sites use for a WorkRef.
type CitingWork = WorkRef

// rawWorkRef is the minimal projection of a single work used to resolve a DOI
// to its OpenAlex ID and global citation count.
type rawWorkRef struct {
	ID           string `json:"id"`
	CitedByCount int    `json:"cited_by_count"`
}

// rawCitingWork is the projection of a work on either side of a citation edge.
type rawCitingWork struct {
	ID              string `json:"id"`
	DOI             string `json:"doi"`
	Title           string `json:"title"`
	PublicationYear int    `json:"publication_year"`
	Authorships     []struct {
		Author struct {
			ID          string `json:"id"`
			DisplayName string `json:"display_name"`
		} `json:"author"`
	} `json:"authorships"`
	PrimaryLocation struct {
		Source struct {
			DisplayName string `json:"display_name"`
			Type        string `json:"type"`
		} `json:"source"`
	} `json:"primary_location"`
	// CitedByCount is a pointer so a projection that did not select it (or a
	// response that omitted it) reads as unknown rather than as 0.
	CitedByCount *int `json:"cited_by_count"`
}

type relatedResponse struct {
	Results []rawCitingWork `json:"results"`
	Meta    struct {
		NextCursor string `json:"next_cursor"`
	} `json:"meta"`
}

// toWorkRef flattens the raw projection into a WorkRef.
func (rw rawCitingWork) toWorkRef() WorkRef {
	names := make([]string, 0, len(rw.Authorships))
	for _, a := range rw.Authorships {
		if n := strings.TrimSpace(a.Author.DisplayName); n != "" {
			names = append(names, n)
		}
	}
	year := ""
	if rw.PublicationYear > 0 {
		year = strconv.Itoa(rw.PublicationYear)
	}
	ref := WorkRef{
		ID:        extractOpenAlexID(rw.ID),
		DOI:       normalizeDOI(rw.DOI),
		Title:     strings.TrimSpace(rw.Title),
		Authors:   strings.Join(names, "; "),
		PubYear:   year,
		Venue:     strings.TrimSpace(rw.PrimaryLocation.Source.DisplayName),
		VenueType: strings.TrimSpace(rw.PrimaryLocation.Source.Type),
	}
	if rw.CitedByCount != nil {
		ref.CitedByCount = *rw.CitedByCount
		ref.HasCitedBy = true
	}
	return ref
}

// extractOpenAlexID returns the bare work ID (e.g. "W2741809807") from an
// OpenAlex entity URL such as "https://openalex.org/W2741809807".
func extractOpenAlexID(id string) string {
	if i := strings.LastIndex(id, "/"); i >= 0 {
		return id[i+1:]
	}
	return id
}

// resolveWork fetches the minimal record for a DOI. Returns nil (and nil error)
// when OpenAlex has no record of the DOI.
func (c *Client) resolveWork(ctx context.Context, doi string) (*rawWorkRef, error) {
	nd := normalizeDOI(doi)
	if !doiPattern.MatchString(nd) {
		return nil, fmt.Errorf("openalex: invalid DOI format: %q", doi)
	}
	body, err := c.get(ctx, baseURL+"/works/doi:"+nd+"?select=id,cited_by_count")
	if err != nil {
		return nil, err
	}
	if body == nil {
		return nil, nil
	}
	var work rawWorkRef
	if err := json.Unmarshal(body, &work); err != nil {
		return nil, fmt.Errorf("openalex: unmarshal work: %w", err)
	}
	return &work, nil
}

// GetCitationCount returns the global number of incoming citations OpenAlex
// records for the given DOI. Returns 0 (nil error) when the DOI is not found.
// Used as a fallback when OpenCitations has no record of a paper.
func (c *Client) GetCitationCount(ctx context.Context, doi string) (int, error) {
	work, err := c.resolveWork(ctx, doi)
	if err != nil || work == nil {
		return 0, err
	}
	return work.CitedByCount, nil
}

// GetCitingWorks returns up to limit papers that cite the given DOI, sourced
// from OpenAlex. It resolves the DOI to an OpenAlex work, then pages through
// the works that cite it. Citers without a DOI are skipped, since the discovery
// surface dedupes on DOI. Returns an empty slice (nil error) when OpenAlex has
// no record of the DOI or it has no citers. A partial result is returned
// alongside any error encountered mid-paging.
//
// This complements OpenCitations: the two indexes have different coverage — many
// papers (notably recent ones or those in niche venues) are absent from one and
// present in the other — so callers merge both lists rather than picking one.
func (c *Client) GetCitingWorks(ctx context.Context, doi string, limit int) ([]CitingWork, error) {
	if limit <= 0 || limit > maxCitingWorks {
		limit = maxCitingWorks
	}

	work, err := c.resolveWork(ctx, doi)
	if err != nil || work == nil {
		return nil, err
	}
	workID := extractOpenAlexID(work.ID)
	if workID == "" || work.CitedByCount == 0 {
		return nil, nil
	}

	filter := "cites:" + workID
	if work.CitedByCount <= limit {
		// Every citer fits: order does not matter.
		return c.pageWorksByFilter(ctx, filter, "", limit, work.CitedByCount)
	}
	// More citers than the budget. Without a sort the sample would be whatever
	// OpenAlex lists first, which for a well-cited paper is rarely the work
	// published since the reader last looked. Spend most of the budget on the
	// newest citers, which is what discovery exists to surface, and the rest
	// on the most cited, which a reader of the field should not miss.
	newest := limit * newestCiterShare / 100
	out, err := c.pageWorksByFilter(ctx, filter, "publication_date:desc", newest, newest)
	if err != nil {
		return out, err
	}
	seen := make(map[string]bool, len(out))
	for _, w := range out {
		seen[w.DOI] = true
	}
	// Ask for a little more than the remainder: some of the most cited will
	// also be among the newest.
	cited, err := c.pageWorksByFilter(ctx, filter, "cited_by_count:desc", limit-len(out)+newest/2, limit-len(out))
	for _, w := range cited {
		if len(out) >= limit {
			break
		}
		if !seen[w.DOI] {
			seen[w.DOI] = true
			out = append(out, w)
		}
	}
	return out, err
}

// newestCiterShare is the percentage of a capped citer budget spent on the
// newest citers; the rest goes to the most cited.
const newestCiterShare = 60

// referencedWorksResponse is the projection used to read a work's own reference
// list: OpenAlex exposes it as an array of entity URLs on the work itself.
type referencedWorksResponse struct {
	ReferencedWorks []string `json:"referenced_works"`
}

// GetReferencedWorks returns up to limit of the works the given DOI cites — the
// outgoing direction of GetCitingWorks.
//
// It takes at least two round-trips by construction: the work object carries its
// reference list as bare OpenAlex IDs with no bibliographic detail, so the IDs
// are resolved in a second call, batched enrichBatchSize at a time. A typical
// paper's reference list fits in one such batch.
//
// References OpenAlex has no DOI for are skipped, since callers key references
// on DOI. Returns an empty slice (nil error) when OpenAlex has no record of the
// DOI or the work has no reference list. A partial result is returned alongside
// any error encountered mid-resolution.
func (c *Client) GetReferencedWorks(ctx context.Context, doi string, limit int) ([]WorkRef, error) {
	if limit <= 0 || limit > maxReferencedWorks {
		limit = maxReferencedWorks
	}

	nd := normalizeDOI(doi)
	if !doiPattern.MatchString(nd) {
		return nil, fmt.Errorf("openalex: invalid DOI format: %q", doi)
	}

	body, err := c.get(ctx, baseURL+"/works/doi:"+nd+"?select=referenced_works")
	if err != nil {
		return nil, err
	}
	if body == nil {
		return nil, nil
	}
	var work referencedWorksResponse
	if err := json.Unmarshal(body, &work); err != nil {
		return nil, fmt.Errorf("openalex: unmarshal referenced works: %w", err)
	}

	ids := make([]string, 0, min(limit, len(work.ReferencedWorks)))
	seen := make(map[string]bool, len(work.ReferencedWorks))
	for _, raw := range work.ReferencedWorks {
		id := extractOpenAlexID(strings.TrimSpace(raw))
		if id == "" || seen[id] || len(ids) >= limit {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return nil, nil
	}

	return c.fetchWorksByIDs(ctx, ids)
}

// fetchWorksByIDs resolves bare OpenAlex work IDs to bibliographic records,
// batching enrichBatchSize IDs into each OR-filtered request. Works without a
// DOI are skipped. Results come back in whatever order OpenAlex lists them,
// since a reference list has no meaningful order to preserve. A partial result
// is returned alongside any error.
func (c *Client) fetchWorksByIDs(ctx context.Context, ids []string) ([]WorkRef, error) {
	out := make([]WorkRef, 0, len(ids))

	for start := 0; start < len(ids); start += enrichBatchSize {
		end := min(start+enrichBatchSize, len(ids))
		batch := ids[start:end]

		q := url.Values{}
		q.Set("filter", "ids.openalex:"+strings.Join(batch, "|"))
		q.Set("select", relatedSelectFields)
		q.Set("per_page", strconv.Itoa(len(batch)))

		body, err := c.get(ctx, baseURL+"/works?"+q.Encode())
		if err != nil {
			return out, err
		}
		if body == nil {
			continue
		}
		var page relatedResponse
		if err := json.Unmarshal(body, &page); err != nil {
			return out, fmt.Errorf("openalex: unmarshal works by id: %w", err)
		}
		for i := range page.Results {
			w := page.Results[i].toWorkRef()
			if w.DOI == "" {
				continue
			}
			out = append(out, w)
		}
	}
	return out, nil
}

// pageWorksByFilter pages the /works listing for the given filter until limit
// results with a DOI have been collected or the cursor runs out. capacity sizes
// the result slice up-front. Works without a DOI are skipped. A partial result
// is returned alongside any error.
//
// sort is an OpenAlex sort expression ("publication_date:desc"), "" for the
// API's default order.
func (c *Client) pageWorksByFilter(ctx context.Context, filter, sort string, limit, capacity int) ([]WorkRef, error) {
	if capacity < 0 || capacity > limit {
		capacity = limit
	}
	out := make([]WorkRef, 0, capacity)
	cursor := "*"
	for len(out) < limit && cursor != "" {
		q := url.Values{}
		q.Set("filter", filter)
		if sort != "" {
			q.Set("sort", sort)
		}
		q.Set("select", relatedSelectFields)
		q.Set("per_page", strconv.Itoa(min(citingPageSize, limit-len(out))))
		q.Set("cursor", cursor)

		body, err := c.get(ctx, baseURL+"/works?"+q.Encode())
		if err != nil {
			return out, err
		}
		if body == nil {
			break
		}
		var page relatedResponse
		if err := json.Unmarshal(body, &page); err != nil {
			return out, fmt.Errorf("openalex: unmarshal works for %s: %w", filter, err)
		}
		if len(page.Results) == 0 {
			break
		}
		for i := range page.Results {
			w := page.Results[i].toWorkRef()
			if w.DOI == "" {
				continue
			}
			out = append(out, w)
			if len(out) >= limit {
				break
			}
		}
		cursor = page.Meta.NextCursor
	}
	return out, nil
}

// SearchHit is one result of a free-text work search.
type SearchHit struct {
	WorkRef
	// Type is OpenAlex's work type ("article", "book-chapter", "preprint", …).
	Type string
	// Score is OpenAlex's relevance score; it only orders one result list.
	Score float64
}

type rawSearchHit struct {
	rawCitingWork
	Type           string  `json:"type"`
	RelevanceScore float64 `json:"relevance_score"`
}

// SearchWorks runs OpenAlex's full-text work search (the search parameter,
// which covers titles, abstracts and full text) and returns the hits best
// first. The free-text parameter is used rather than a title.search filter
// because filter values cannot carry the commas and colons titles routinely
// contain. Like any search it always returns something; callers verify.
func (c *Client) SearchWorks(ctx context.Context, query string, limit int) ([]SearchHit, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, fmt.Errorf("openalex: empty search")
	}
	if limit <= 0 || limit > 25 {
		limit = 5
	}
	q := url.Values{}
	q.Set("search", query)
	q.Set("per_page", strconv.Itoa(limit))
	q.Set("select", relatedSelectFields+",type,relevance_score")

	body, err := c.get(ctx, baseURL+"/works?"+q.Encode())
	if err != nil {
		return nil, err
	}
	if body == nil {
		return nil, nil
	}
	var parsed struct {
		Results []rawSearchHit `json:"results"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("openalex: unmarshal search: %w", err)
	}
	out := make([]SearchHit, 0, len(parsed.Results))
	for _, r := range parsed.Results {
		out = append(out, SearchHit{WorkRef: r.toWorkRef(), Type: r.Type, Score: r.RelevanceScore})
	}
	return out, nil
}
