package openalex

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

// Author is one person as OpenAlex identifies them: a disambiguated author
// profile rather than a name. Two people called "Wei Zhang" are two Authors.
type Author struct {
	// ID is the bare OpenAlex author ID, e.g. "A5023888391".
	ID string `json:"id"`
	// Name is the profile's display name.
	Name string `json:"name"`
	// ORCID is the bare identifier ("0000-0002-1825-0097"), "" when unknown.
	ORCID string `json:"orcid,omitempty"`
	// Affiliation is the institution the author gave on the paper they were
	// resolved from, "" when the paper lists none.
	Affiliation string `json:"affiliation,omitempty"`
}

// AuthorWork is one row of an author's publication list.
type AuthorWork struct {
	DOI          string
	Title        string
	Authors      []string
	Year         int
	Venue        string
	Type         string
	CitedByCount int
}

// authorIDPattern is the bare form of an OpenAlex author ID.
var authorIDPattern = regexp.MustCompile(`^A\d{1,15}$`)

// ValidAuthorID reports whether s is a bare OpenAlex author ID.
func ValidAuthorID(s string) bool { return authorIDPattern.MatchString(s) }

type rawAuthorship struct {
	Author struct {
		ID          string `json:"id"`
		DisplayName string `json:"display_name"`
		ORCID       string `json:"orcid"`
	} `json:"author"`
	// RawAuthorName is the name as printed on the paper, which is what a
	// library record usually carries; the profile's display name can differ.
	RawAuthorName string `json:"raw_author_name"`
	Institutions  []struct {
		DisplayName string `json:"display_name"`
	} `json:"institutions"`
}

// ResolveAuthor finds which OpenAlex author profile a name on a given paper
// belongs to. The paper is what makes the name unambiguous: among the handful
// of people who wrote it there is normally exactly one that the name can mean.
//
// Returns nil (and nil error) when OpenAlex does not know the paper, or when
// none — or more than one — of its authors fits the name.
func (c *Client) ResolveAuthor(ctx context.Context, doi, name string) (*Author, error) {
	nd := normalizeDOI(doi)
	if !doiPattern.MatchString(nd) {
		return nil, fmt.Errorf("openalex: invalid DOI format: %q", doi)
	}
	body, err := c.get(ctx, baseURL+"/works/doi:"+nd+"?select=authorships")
	if err != nil {
		return nil, err
	}
	if body == nil {
		return nil, nil
	}
	var work struct {
		Authorships []rawAuthorship `json:"authorships"`
	}
	if err := json.Unmarshal(body, &work); err != nil {
		return nil, fmt.Errorf("openalex: unmarshal authorships: %w", err)
	}

	candidates := make([][]string, len(work.Authorships))
	for i, a := range work.Authorships {
		candidates[i] = []string{a.Author.DisplayName, a.RawAuthorName}
	}
	i := matchAuthorName(name, candidates)
	if i < 0 {
		return nil, nil
	}
	a := work.Authorships[i]
	id := extractOpenAlexID(a.Author.ID)
	if !ValidAuthorID(id) {
		return nil, nil
	}
	out := &Author{
		ID:    id,
		Name:  strings.TrimSpace(a.Author.DisplayName),
		ORCID: extractOpenAlexID(a.Author.ORCID),
	}
	if len(a.Institutions) > 0 {
		out.Affiliation = strings.TrimSpace(a.Institutions[0].DisplayName)
	}
	return out, nil
}

// authorWorksSelectFields is the projection for an author's publication list.
const authorWorksSelectFields = "doi,title,publication_year,authorships,primary_location,type,cited_by_count"

// maxAuthorWorksWindow is how deep OpenAlex's page-number paging reaches.
const maxAuthorWorksWindow = 10000

// WorksByAuthor lists one author profile's works that have a DOI, most cited
// first, and reports how many there are in all. offset/rows page through them.
func (c *Client) WorksByAuthor(ctx context.Context, authorID string, offset, rows int) ([]AuthorWork, int, error) {
	if !ValidAuthorID(authorID) {
		return nil, 0, fmt.Errorf("openalex: invalid author id: %q", authorID)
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
	if offset+rows > maxAuthorWorksWindow {
		return nil, 0, fmt.Errorf("openalex: offset %d is past the paging window", offset)
	}

	q := url.Values{}
	// Rows are keyed by DOI everywhere downstream (import, library matching),
	// so works without one are left out of both the list and the count.
	q.Set("filter", "author.id:"+authorID+",has_doi:true")
	q.Set("sort", "cited_by_count:desc")
	q.Set("select", authorWorksSelectFields)
	q.Set("per_page", strconv.Itoa(rows))
	q.Set("page", strconv.Itoa(offset/rows+1))

	body, err := c.get(ctx, baseURL+"/works?"+q.Encode())
	if err != nil {
		return nil, 0, err
	}
	if body == nil {
		return nil, 0, nil
	}
	var page struct {
		Meta struct {
			Count int `json:"count"`
		} `json:"meta"`
		Results []struct {
			DOI             string `json:"doi"`
			Title           string `json:"title"`
			PublicationYear int    `json:"publication_year"`
			Type            string `json:"type"`
			CitedByCount    int    `json:"cited_by_count"`
			Authorships     []struct {
				Author struct {
					DisplayName string `json:"display_name"`
				} `json:"author"`
			} `json:"authorships"`
			PrimaryLocation struct {
				Source struct {
					DisplayName string `json:"display_name"`
				} `json:"source"`
			} `json:"primary_location"`
		} `json:"results"`
	}
	if err := json.Unmarshal(body, &page); err != nil {
		return nil, 0, fmt.Errorf("openalex: unmarshal author works: %w", err)
	}

	out := make([]AuthorWork, 0, len(page.Results))
	for _, r := range page.Results {
		doi := normalizeDOI(r.DOI)
		if doi == "" {
			continue
		}
		names := make([]string, 0, len(r.Authorships))
		for _, a := range r.Authorships {
			if n := strings.TrimSpace(a.Author.DisplayName); n != "" {
				names = append(names, n)
			}
		}
		out = append(out, AuthorWork{
			DOI:          doi,
			Title:        strings.TrimSpace(r.Title),
			Authors:      names,
			Year:         r.PublicationYear,
			Venue:        strings.TrimSpace(r.PrimaryLocation.Source.DisplayName),
			Type:         strings.TrimSpace(r.Type),
			CitedByCount: r.CitedByCount,
		})
	}
	return out, page.Meta.Count, nil
}

// ── Matching a name to one of a paper's authors ─────────────────────────

var foldDiacritics = transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)

// nameTokens lower-cases a name, folds accents, drops punctuation and returns
// its words. "Zhang, Wei" is read as family-first and turned around, so it
// tokenises like "Wei Zhang".
func nameTokens(s string) []string {
	if i := strings.Index(s, ","); i >= 0 {
		s = s[i+1:] + " " + s[:i]
	}
	if folded, _, err := transform.String(foldDiacritics, s); err == nil {
		s = folded
	}
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r)
	})
}

// nameFit grades how well two tokenised names agree, 0 for not at all. Higher
// is stricter:
//
//	3 — the same words in the same order ("Wei Zhang" / "wei zhang")
//	2 — the same words in another order ("Zhang Wei" / "Wei Zhang")
//	1 — the same family name, and given names that agree as far as they are
//	    spelled out ("W. Zhang" / "Wei Zhang", "J. P. Smith" / "John Smith")
func nameFit(a, b []string) int {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	if strings.Join(a, " ") == strings.Join(b, " ") {
		return 3
	}
	if len(a) == len(b) {
		sa, sb := append([]string(nil), a...), append([]string(nil), b...)
		sort.Strings(sa)
		sort.Strings(sb)
		if strings.Join(sa, " ") == strings.Join(sb, " ") {
			return 2
		}
	}
	if len(a) < 2 || len(b) < 2 || a[len(a)-1] != b[len(b)-1] {
		return 0
	}
	// Given names: compare position by position for as many as both carry. An
	// initial agrees with any name it starts.
	ga, gb := a[:len(a)-1], b[:len(b)-1]
	for i := 0; i < len(ga) && i < len(gb); i++ {
		x, y := ga[i], gb[i]
		if len(x) > len(y) {
			x, y = y, x
		}
		if x == y || (len([]rune(x)) == 1 && strings.HasPrefix(y, x)) {
			continue
		}
		return 0
	}
	return 1
}

// matchAuthorName picks the one author a name can mean. candidates[i] holds
// the spellings known for author i. The best grade wins, and only if a single
// author reaches it: two co-authors who both fit ("W. Zhang" on a paper by Wei
// Zhang and Wen Zhang) is no answer. Returns -1 when there is none.
func matchAuthorName(name string, candidates [][]string) int {
	want := nameTokens(name)
	best, at, tied := 0, -1, false
	for i, spellings := range candidates {
		fit := 0
		for _, s := range spellings {
			fit = max(fit, nameFit(want, nameTokens(s)))
		}
		switch {
		case fit == 0:
		case fit > best:
			best, at, tied = fit, i, false
		case fit == best:
			tied = true
		}
	}
	if tied {
		return -1
	}
	return at
}
