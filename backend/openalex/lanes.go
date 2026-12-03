package openalex

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// ── Lookups behind discovery's lanes ────────────────────────────────────────
//
// Discovery's "shares references" and "related work" lanes look at the works
// around a collection rather than at the works citing it. Every call here is
// batched: a collection's lanes are refreshed weekly in a handful of requests,
// however many papers it holds.

// CouplingWork is a work found by WorksCitingAny, with the subset of the
// queried works it cites.
type CouplingWork struct {
	WorkRef
	// Cites are the queried OpenAlex IDs this work's reference list contains.
	Cites []string
}

// maxOrValues is how many values OpenAlex accepts OR-ed in one filter.
const maxOrValues = 100

// ResolveWorkIDs maps DOIs to bare OpenAlex work IDs, batching enrichBatchSize
// DOIs into each request. DOIs OpenAlex does not know are absent. A partial
// result is returned alongside any error.
func (c *Client) ResolveWorkIDs(ctx context.Context, dois []string) (map[string]string, error) {
	out := map[string]string{}
	valid := validDOIs(dois)
	for start := 0; start < len(valid); start += enrichBatchSize {
		batch := valid[start:min(start+enrichBatchSize, len(valid))]
		q := url.Values{}
		q.Set("filter", "doi:"+strings.Join(batch, "|"))
		q.Set("select", "id,doi")
		q.Set("per_page", strconv.Itoa(len(batch)))
		body, err := c.get(ctx, baseURL+"/works?"+q.Encode())
		if err != nil {
			return out, err
		}
		if body == nil {
			continue
		}
		var page struct {
			Results []struct {
				ID  string `json:"id"`
				DOI string `json:"doi"`
			} `json:"results"`
		}
		if err := json.Unmarshal(body, &page); err != nil {
			return out, fmt.Errorf("openalex: unmarshal ids: %w", err)
		}
		for _, r := range page.Results {
			if d, id := normalizeDOI(r.DOI), extractOpenAlexID(r.ID); d != "" && id != "" {
				out[d] = id
			}
		}
	}
	return out, nil
}

// WorksCitingAny lists works citing at least one of ids (at most maxOrValues
// are used), published on or after fromDate ("2024-01-01"; "" for any date),
// newest first, up to limit. Each result says which of ids it cites, read off
// its own reference list. Works without a DOI are skipped.
func (c *Client) WorksCitingAny(ctx context.Context, ids []string, fromDate string, limit int) ([]CouplingWork, error) {
	if len(ids) == 0 || limit <= 0 {
		return nil, nil
	}
	if len(ids) > maxOrValues {
		ids = ids[:maxOrValues]
	}
	wanted := make(map[string]bool, len(ids))
	for _, id := range ids {
		wanted[id] = true
	}
	filter := "cites:" + strings.Join(ids, "|")
	if fromDate != "" {
		filter += ",from_publication_date:" + fromDate
	}

	var out []CouplingWork
	cursor := "*"
	for len(out) < limit && cursor != "" {
		q := url.Values{}
		q.Set("filter", filter)
		q.Set("sort", "publication_date:desc")
		q.Set("select", relatedSelectFields+",referenced_works")
		q.Set("per_page", strconv.Itoa(min(citingPageSize, limit-len(out))))
		q.Set("cursor", cursor)
		body, err := c.get(ctx, baseURL+"/works?"+q.Encode())
		if err != nil {
			return out, err
		}
		if body == nil {
			break
		}
		var page struct {
			Results []struct {
				rawCitingWork
				ReferencedWorks []string `json:"referenced_works"`
			} `json:"results"`
			Meta struct {
				NextCursor string `json:"next_cursor"`
			} `json:"meta"`
		}
		if err := json.Unmarshal(body, &page); err != nil {
			return out, fmt.Errorf("openalex: unmarshal coupling works: %w", err)
		}
		if len(page.Results) == 0 {
			break
		}
		for _, r := range page.Results {
			w := r.toWorkRef()
			if w.DOI == "" {
				continue
			}
			cw := CouplingWork{WorkRef: w}
			for _, ref := range r.ReferencedWorks {
				if id := extractOpenAlexID(ref); wanted[id] {
					cw.Cites = append(cw.Cites, id)
				}
			}
			out = append(out, cw)
			if len(out) >= limit {
				break
			}
		}
		cursor = page.Meta.NextCursor
	}
	return out, nil
}

// RelatedWorkIDs returns, for each of dois OpenAlex knows, the bare IDs of the
// works it lists as related (its related_works, computed from shared concepts
// and citations). A partial result is returned alongside any error.
func (c *Client) RelatedWorkIDs(ctx context.Context, dois []string) (map[string][]string, error) {
	out := map[string][]string{}
	valid := validDOIs(dois)
	for start := 0; start < len(valid); start += enrichBatchSize {
		batch := valid[start:min(start+enrichBatchSize, len(valid))]
		q := url.Values{}
		q.Set("filter", "doi:"+strings.Join(batch, "|"))
		q.Set("select", "doi,related_works")
		q.Set("per_page", strconv.Itoa(len(batch)))
		body, err := c.get(ctx, baseURL+"/works?"+q.Encode())
		if err != nil {
			return out, err
		}
		if body == nil {
			continue
		}
		var page struct {
			Results []struct {
				DOI          string   `json:"doi"`
				RelatedWorks []string `json:"related_works"`
			} `json:"results"`
		}
		if err := json.Unmarshal(body, &page); err != nil {
			return out, fmt.Errorf("openalex: unmarshal related works: %w", err)
		}
		for _, r := range page.Results {
			d := normalizeDOI(r.DOI)
			if d == "" {
				continue
			}
			for _, rw := range r.RelatedWorks {
				if id := extractOpenAlexID(rw); id != "" {
					out[d] = append(out[d], id)
				}
			}
		}
	}
	return out, nil
}

// WorksByIDs resolves bare OpenAlex work IDs to bibliographic records (see
// fetchWorksByIDs). Works without a DOI are skipped.
func (c *Client) WorksByIDs(ctx context.Context, ids []string) ([]WorkRef, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	return c.fetchWorksByIDs(ctx, ids)
}

// validDOIs normalises and dedupes DOIs, dropping any that are malformed.
func validDOIs(dois []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, d := range dois {
		nd := normalizeDOI(d)
		if nd == "" || seen[nd] || !doiPattern.MatchString(nd) {
			continue
		}
		seen[nd] = true
		out = append(out, nd)
	}
	return out
}

// AuthorRecentWork is a recent work by one or more of the authors asked about.
type AuthorRecentWork struct {
	WorkRef
	// PubDate is the publication date ("2026-10-01"), "" when unknown.
	PubDate string
	// AuthorIDs are the asked-about authors on its byline.
	AuthorIDs []string
}

// RecentWorksByAuthors lists works by any of authorIDs (bare OpenAlex author
// IDs, at most maxOrValues) published on or after fromDate, newest first, up
// to limit. Works without a DOI are skipped.
func (c *Client) RecentWorksByAuthors(ctx context.Context, authorIDs []string, fromDate string, limit int) ([]AuthorRecentWork, error) {
	if len(authorIDs) == 0 || limit <= 0 {
		return nil, nil
	}
	if len(authorIDs) > maxOrValues {
		authorIDs = authorIDs[:maxOrValues]
	}
	wanted := make(map[string]bool, len(authorIDs))
	for _, id := range authorIDs {
		wanted[strings.ToUpper(id)] = true
	}
	filter := "author.id:" + strings.Join(authorIDs, "|")
	if fromDate != "" {
		filter += ",from_publication_date:" + fromDate
	}

	var out []AuthorRecentWork
	cursor := "*"
	for len(out) < limit && cursor != "" {
		q := url.Values{}
		q.Set("filter", filter)
		q.Set("sort", "publication_date:desc")
		q.Set("select", relatedSelectFields+",publication_date")
		q.Set("per_page", strconv.Itoa(min(citingPageSize, limit-len(out))))
		q.Set("cursor", cursor)
		body, err := c.get(ctx, baseURL+"/works?"+q.Encode())
		if err != nil {
			return out, err
		}
		if body == nil {
			break
		}
		var page struct {
			Results []struct {
				rawCitingWork
				PublicationDate string `json:"publication_date"`
			} `json:"results"`
			Meta struct {
				NextCursor string `json:"next_cursor"`
			} `json:"meta"`
		}
		if err := json.Unmarshal(body, &page); err != nil {
			return out, fmt.Errorf("openalex: unmarshal author works: %w", err)
		}
		if len(page.Results) == 0 {
			break
		}
		for _, r := range page.Results {
			aw := AuthorRecentWork{WorkRef: r.toWorkRef(), PubDate: r.PublicationDate}
			for _, a := range r.Authorships {
				if id := extractOpenAlexID(a.Author.ID); wanted[strings.ToUpper(id)] {
					aw.AuthorIDs = append(aw.AuthorIDs, id)
				}
			}
			if aw.DOI == "" || len(aw.AuthorIDs) == 0 {
				continue
			}
			out = append(out, aw)
			if len(out) >= limit {
				break
			}
		}
		cursor = page.Meta.NextCursor
	}
	return out, nil
}

// TopicMatch is one work found by SearchRecentWorks.
type TopicMatch struct {
	WorkRef
	PubDate  string
	Abstract string
	Type     string
	// Score is OpenAlex's relevance score. It only orders one result list.
	Score float64
}

// maxTopicResults is the most one topic search returns: one request.
const maxTopicResults = 200

// topicSkipTypes are work types a topic watch never offers: they match a
// query's words without being research.
var topicSkipTypes = map[string]bool{
	"paratext": true, "erratum": true, "retraction": true, "editorial": true, "letter": true, "peer-review": true,
}

// SearchRecentWorks runs OpenAlex's full-text search (titles, abstracts and
// full text) for query, restricted to works published on or after fromDate
// ("2025-01-01"; "" for any date), and returns up to limit (at most 200) of
// them by relevance, in one request. Works without a DOI, and front matter,
// errata and the like, are skipped. Like any search it always returns
// something; callers filter.
func (c *Client) SearchRecentWorks(ctx context.Context, query, fromDate string, limit int) ([]TopicMatch, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, fmt.Errorf("openalex: empty search")
	}
	if limit <= 0 || limit > maxTopicResults {
		limit = maxTopicResults
	}
	q := url.Values{}
	q.Set("search", query)
	if fromDate != "" {
		q.Set("filter", "from_publication_date:"+fromDate)
	}
	q.Set("sort", "relevance_score:desc")
	q.Set("per_page", strconv.Itoa(limit))
	q.Set("select", relatedSelectFields+",publication_date,abstract_inverted_index,type,relevance_score")
	body, err := c.get(ctx, baseURL+"/works?"+q.Encode())
	if err != nil {
		return nil, err
	}
	if body == nil {
		return nil, nil
	}
	var page struct {
		Results []struct {
			rawCitingWork
			PublicationDate       string           `json:"publication_date"`
			AbstractInvertedIndex map[string][]int `json:"abstract_inverted_index"`
			Type                  string           `json:"type"`
			RelevanceScore        float64          `json:"relevance_score"`
		} `json:"results"`
	}
	if err := json.Unmarshal(body, &page); err != nil {
		return nil, fmt.Errorf("openalex: unmarshal topic search: %w", err)
	}
	out := make([]TopicMatch, 0, len(page.Results))
	for _, r := range page.Results {
		m := TopicMatch{
			WorkRef:  r.toWorkRef(),
			PubDate:  r.PublicationDate,
			Abstract: reconstructAbstract(r.AbstractInvertedIndex),
			Type:     r.Type,
			Score:    r.RelevanceScore,
		}
		if m.DOI == "" || topicSkipTypes[strings.ToLower(m.Type)] {
			continue
		}
		out = append(out, m)
	}
	return out, nil
}
