package rag

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"golang.org/x/time/rate"

	"github.com/Jumpst3r/amberglow/backend/netegress"
	"github.com/Jumpst3r/amberglow/backend/reqmetrics"
)

// arXiv DOIs (10.48550/arXiv.<id>) are registered with DataCite, not
// Crossref, so a Crossref lookup for one always misses. arXiv's own API is
// the record for them, and the one place the paper's primary subject class
// (cs.CR, math.PR, …) is published — what BibTeX's primaryclass field and
// Google Scholar's "arXiv preprint arXiv:<id>" citations are built from.

const arxivDOIPrefix = "10.48550/arxiv."

// arxivIDFromDOI returns the arXiv identifier inside an arXiv DOI, or "".
func arxivIDFromDOI(doi string) string {
	d := strings.TrimSpace(doi)
	for _, p := range []string{"https://doi.org/", "http://doi.org/", "https://dx.doi.org/", "http://dx.doi.org/", "doi:"} {
		if len(d) >= len(p) && strings.EqualFold(d[:len(p)], p) {
			d = strings.TrimSpace(d[len(p):])
			break
		}
	}
	// Case kept: an old-style id carries its subject class ("math.GT/0309136").
	if len(d) <= len(arxivDOIPrefix) || !strings.EqualFold(d[:len(arxivDOIPrefix)], arxivDOIPrefix) {
		return ""
	}
	id := d[len(arxivDOIPrefix):]
	if !arxivIDPattern.MatchString(id) {
		return ""
	}
	return id
}

// IsArxivDOI reports whether doi is an arXiv DataCite DOI.
func IsArxivDOI(doi string) bool { return arxivIDFromDOI(doi) != "" }

// New-style (2106.09685, optionally versioned) and old-style (hep-th/9901001) ids.
var arxivIDPattern = regexp.MustCompile(`^(?:\d{4}\.\d{4,5}|[a-z-]+(?:\.[A-Za-z-]+)?/\d{7})(?:v\d+)?$`)

// arxivLookup fetches the CSL-JSON record for an arXiv id; nil when arXiv has
// no such paper. Swappable in tests.
var arxivLookup = func(ctx context.Context, id string) (json.RawMessage, error) {
	return defaultArxivClient.record(ctx, id)
}

type arxivClient struct {
	http    *http.Client
	limiter *rate.Limiter
}

// arXiv asks API clients for no more than one request every three seconds.
var defaultArxivClient = &arxivClient{
	http:    &http.Client{Timeout: 10 * time.Second, Transport: reqmetrics.Transport("arxiv", netegress.RoundTripper())},
	limiter: rate.NewLimiter(rate.Every(3*time.Second), 1),
}

// arxivFeed is the slice of arXiv's Atom response a citation needs.
type arxivFeed struct {
	Entries []struct {
		ID        string `xml:"id"`
		Title     string `xml:"title"`
		Published string `xml:"published"`
		Authors   []struct {
			Name string `xml:"name"`
		} `xml:"author"`
		PrimaryCategory struct {
			Term string `xml:"term,attr"`
		} `xml:"http://arxiv.org/schemas/atom primary_category"`
	} `xml:"entry"`
}

func (c *arxivClient) record(ctx context.Context, id string) (json.RawMessage, error) {
	if err := c.limiter.Wait(ctx); err != nil {
		return nil, fmt.Errorf("arxiv: rate limiter: %w", err)
	}
	u := "https://export.arxiv.org/api/query?id_list=" + url.QueryEscape(id) + "&max_results=1"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, fmt.Errorf("arxiv: build request: %w", err)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("arxiv: GET: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("arxiv: GET %s: status %d", u, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("arxiv: read: %w", err)
	}
	return arxivCSL(body, id)
}

// arxivCSL turns arXiv's Atom response into the CSL-JSON record cached in
// raw_csl: a preprint posted to arXiv, plus the non-standard "primary-class"
// that bibgen reads back for BibTeX's primaryclass field. nil means arXiv
// returned no entry for the id (its "error" entries carry no title).
func arxivCSL(body []byte, id string) (json.RawMessage, error) {
	var feed arxivFeed
	if err := xml.Unmarshal(body, &feed); err != nil {
		return nil, fmt.Errorf("arxiv: parse: %w", err)
	}
	if len(feed.Entries) == 0 {
		return nil, nil
	}
	e := feed.Entries[0]
	title := strings.Join(strings.Fields(e.Title), " ")
	if title == "" || strings.EqualFold(title, "Error") {
		return nil, nil
	}
	bare := strings.TrimSuffix(id, versionSuffix(id))
	rec := map[string]any{
		"type":      "article",
		"genre":     "preprint",
		"title":     title,
		"publisher": "arXiv",
		"number":    bare,
		"DOI":       "10.48550/arXiv." + bare,
	}
	if cls := strings.TrimSpace(e.PrimaryCategory.Term); cls != "" {
		rec["primary-class"] = cls
	}
	var authors []map[string]string
	for _, a := range e.Authors {
		if name := strings.Join(strings.Fields(a.Name), " "); name != "" {
			authors = append(authors, splitCSLName(name))
		}
	}
	if len(authors) > 0 {
		rec["author"] = authors
	}
	if t, err := time.Parse(time.RFC3339, strings.TrimSpace(e.Published)); err == nil {
		rec["issued"] = map[string]any{"date-parts": [][]int{{t.Year(), int(t.Month()), t.Day()}}}
	}
	return json.Marshal(rec)
}

var arxivVersionRE = regexp.MustCompile(`v\d+$`)

func versionSuffix(id string) string { return arxivVersionRE.FindString(id) }

// splitCSLName splits "Given Names Family" at the last space. arXiv gives
// names as one string; this is the reading BibTeX would make of it too.
func splitCSLName(name string) map[string]string {
	if i := strings.LastIndex(name, " "); i > 0 {
		return map[string]string{"given": name[:i], "family": name[i+1:]}
	}
	return map[string]string{"literal": name}
}
