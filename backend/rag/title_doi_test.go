package rag

import (
	"context"
	"errors"
	"testing"

	"github.com/Jumpst3r/amberglow/backend/crossref"
	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/openalex"
)

// stubTitleSearch replaces both upstream searches for one test.
func stubTitleSearch(t *testing.T, cr func(string) ([]crossref.Work, error), oa func(string) ([]openalex.SearchHit, error)) {
	t.Helper()
	origCR, origOA := titleSearchCrossref, titleSearchOpenAlex
	t.Cleanup(func() { titleSearchCrossref, titleSearchOpenAlex = origCR, origOA })
	titleSearchCrossref = func(_ context.Context, q string) ([]crossref.Work, error) {
		if cr == nil {
			t.Fatalf("Crossref searched unexpectedly for %q", q)
		}
		return cr(q)
	}
	titleSearchOpenAlex = func(_ context.Context, q string) ([]openalex.SearchHit, error) {
		if oa == nil {
			t.Fatalf("OpenAlex searched unexpectedly for %q", q)
		}
		return oa(q)
	}
}

const duality = "The Duality of Technology: Rethinking the Concept of Technology in Organizations"

// The Crossref response below is what the live API returned for this paper's
// query.bibliographic search (trimmed): the right record first, then other
// works by the same author with related titles.
func dualityCrossref(string) ([]crossref.Work, error) {
	return []crossref.Work{
		{DOI: "10.1287/orsc.3.3.398", Title: duality, Type: "journal-article", Year: 1992, Score: 54.8,
			Creators: []crossref.Name{{Given: "Wanda J.", Family: "Orlikowski"}}},
		{DOI: "10.1287/orsc.11.4.404.14600", Title: "Using Technology and Constituting Structures: A Practice Lens for Studying Technology in Organizations",
			Type: "journal-article", Year: 2000, Score: 29.9, Creators: []crossref.Name{{Given: "Wanda J.", Family: "Orlikowski"}}},
	}, nil
}

func TestFindDOIByTitleCrossrefMatch(t *testing.T) {
	var query string
	stubTitleSearch(t, func(q string) ([]crossref.Work, error) { query = q; return dualityCrossref(q) }, nil)

	q := TitleQueryFor(&db.Document{Description: duality, Authors: "Wanda J. Orlikowski"})
	m, ok, err := FindDOIByTitle(context.Background(), q, true, true)
	if err != nil || !ok {
		t.Fatalf("FindDOIByTitle = %+v, %v, %v; want a match", m, ok, err)
	}
	if m.DOI != "10.1287/orsc.3.3.398" || m.Source != "crossref" || m.AuthorsMatched != 1 || m.Year != "1992" {
		t.Fatalf("match = %+v", m)
	}
	if query != duality+" orlikowski" {
		t.Fatalf("bibliographic query = %q; want the title plus surnames", query)
	}
}

func TestFindDOIByTitleUsesStructuredCreators(t *testing.T) {
	stubTitleSearch(t, dualityCrossref, nil)
	// An author string read off a first page with the affiliation in it; the
	// structured creators carry the real surname.
	d := &db.Document{Description: duality, Authors: "Wanda J. Orlikowski, Sloan School of Management",
		Creators: []db.Creator{{Role: db.RoleAuthor, Given: "Wanda J.", Family: "Orlikowski"}}}
	m, ok, _ := FindDOIByTitle(context.Background(), TitleQueryFor(d), true, false)
	if !ok || m.AuthorsCompared != 1 {
		t.Fatalf("match = %+v, %v; want 1/1 authors compared", m, ok)
	}
}

func TestFindDOIByTitleRejects(t *testing.T) {
	cases := []struct {
		name string
		q    TitleQuery
		work crossref.Work
	}{
		{
			name: "different paper by the same author",
			q:    TitleQuery{Title: "Technology and Organization: Contingency All the Way Down", Surnames: []string{"orlikowski"}},
			work: crossref.Work{DOI: "10.1287/orsc.3.3.398", Title: duality, Type: "journal-article", Creators: []crossref.Name{{Family: "Orlikowski"}}},
		},
		{
			name: "same title, no shared author",
			q:    TitleQuery{Title: duality, Surnames: []string{"smith", "jones"}},
			work: crossref.Work{DOI: "10.1/x", Title: duality, Type: "journal-article", Creators: []crossref.Name{{Family: "Orlikowski"}}},
		},
		{
			name: "years too far apart",
			q:    TitleQuery{Title: duality, Surnames: []string{"orlikowski"}, Year: "2010"},
			work: crossref.Work{DOI: "10.1/x", Title: duality, Type: "journal-article", Year: 1992, Creators: []crossref.Name{{Family: "Orlikowski"}}},
		},
		{
			name: "short title without authors",
			q:    TitleQuery{Title: "Introduction"},
			work: crossref.Work{DOI: "10.1/x", Title: "Introduction", Type: "book-chapter"},
		},
		{
			name: "a peer review of the paper",
			q:    TitleQuery{Title: duality, Surnames: []string{"orlikowski"}},
			work: crossref.Work{DOI: "10.1/review", Title: duality, Type: "peer-review", Creators: []crossref.Name{{Family: "Orlikowski"}}},
		},
		{
			name: "subtitle-only difference with no authors to confirm",
			q:    TitleQuery{Title: "The Duality of Technology"},
			work: crossref.Work{DOI: "10.1/x", Title: duality, Type: "journal-article"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stubTitleSearch(t, func(string) ([]crossref.Work, error) { return []crossref.Work{tc.work}, nil },
				func(string) ([]openalex.SearchHit, error) { return nil, nil })
			if m, ok, err := FindDOIByTitle(context.Background(), tc.q, true, true); ok || err != nil {
				t.Fatalf("FindDOIByTitle = %+v, %v, %v; want no match", m, ok, err)
			}
		})
	}
}

func TestFindDOIByTitleAccepts(t *testing.T) {
	cases := []struct {
		name string
		q    TitleQuery
		work crossref.Work
	}{
		{
			name: "OCR slip in the title",
			q:    TitleQuery{Title: "The Duality of Technologv: Rethinking the Concept of Technology in Organisations", Surnames: []string{"orlikowski"}},
			work: crossref.Work{DOI: "10.1/x", Title: duality, Type: "journal-article", Creators: []crossref.Name{{Family: "Orlikowski"}}},
		},
		{
			name: "subtitle missing from the extracted title",
			q:    TitleQuery{Title: "The Duality of Technology in Organizations", Surnames: []string{"orlikowski"}},
			work: crossref.Work{DOI: "10.1/x", Title: "The Duality of Technology in Organizations: A Structurational Model", Type: "journal-article", Creators: []crossref.Name{{Family: "Orlikowski"}}},
		},
		{
			name: "long title, no author string",
			q:    TitleQuery{Title: duality},
			work: crossref.Work{DOI: "10.1/x", Title: duality, Type: "journal-article", Creators: []crossref.Name{{Family: "Orlikowski"}}},
		},
		{
			name: "compound surname matched by its last word",
			q:    TitleQuery{Title: "Process Mining: Data Science in Action Revisited Edition", Surnames: []string{"aalst"}},
			work: crossref.Work{DOI: "10.1/x", Title: "Process Mining: Data Science in Action Revisited Edition", Type: "book", Creators: []crossref.Name{{Family: "van der Aalst"}}},
		},
		{
			name: "preprint a year before the journal issue",
			q:    TitleQuery{Title: duality, Surnames: []string{"orlikowski"}, Year: "1991"},
			work: crossref.Work{DOI: "10.1/x", Title: duality, Type: "journal-article", Year: 1992, Creators: []crossref.Name{{Family: "Orlikowski"}}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stubTitleSearch(t, func(string) ([]crossref.Work, error) { return []crossref.Work{tc.work}, nil }, nil)
			if m, ok, err := FindDOIByTitle(context.Background(), tc.q, true, true); !ok || err != nil || m.DOI != "10.1/x" {
				t.Fatalf("FindDOIByTitle = %+v, %v, %v; want 10.1/x", m, ok, err)
			}
		})
	}
}

func TestFindDOIByTitlePrefersPublishedVersion(t *testing.T) {
	q := TitleQuery{Title: duality, Surnames: []string{"orlikowski"}}
	stubTitleSearch(t, func(string) ([]crossref.Work, error) {
		return []crossref.Work{
			{DOI: "10.2139/ssrn.1", Title: duality, Type: "posted-content", Creators: []crossref.Name{{Family: "Orlikowski"}}},
			{DOI: "10.1287/orsc.3.3.398", Title: duality, Type: "journal-article", Creators: []crossref.Name{{Family: "Orlikowski"}}},
		}, nil
	}, nil)
	m, ok, _ := FindDOIByTitle(context.Background(), q, true, false)
	if !ok || m.DOI != "10.1287/orsc.3.3.398" {
		t.Fatalf("match = %+v; want the journal article over the preprint", m)
	}
}

func TestFindDOIByTitleFallsBackToOpenAlex(t *testing.T) {
	q := TitleQuery{Title: "Attention Is All You Need for Long Arxiv Only Preprints", Surnames: []string{"vaswani"}}
	stubTitleSearch(t,
		func(string) ([]crossref.Work, error) { return nil, errors.New("crossref: circuit open") },
		func(string) ([]openalex.SearchHit, error) {
			return []openalex.SearchHit{
				// OpenAlex holds duplicate records; the one without a DOI is skipped.
				{WorkRef: openalex.WorkRef{Title: q.Title, Authors: "Ashish Vaswani"}, Type: "article"},
				{WorkRef: openalex.WorkRef{DOI: "10.48550/arxiv.1706.03762", Title: q.Title, Authors: "Ashish Vaswani; Noam Shazeer", PubYear: "2017"}, Type: "preprint"},
			}, nil
		})
	m, ok, err := FindDOIByTitle(context.Background(), q, true, true)
	if err != nil || !ok || m.Source != "openalex" || m.DOI != "10.48550/arxiv.1706.03762" {
		t.Fatalf("FindDOIByTitle = %+v, %v, %v; want the OpenAlex DOI", m, ok, err)
	}
}

func TestFindDOIByTitleErrorsOnlyWhenNothingAnswered(t *testing.T) {
	q := TitleQuery{Title: duality, Surnames: []string{"orlikowski"}}
	fail := func(string) ([]crossref.Work, error) { return nil, errors.New("down") }
	failOA := func(string) ([]openalex.SearchHit, error) { return nil, errors.New("down") }
	none := func(string) ([]openalex.SearchHit, error) { return nil, nil }

	stubTitleSearch(t, fail, failOA)
	if _, _, err := FindDOIByTitle(context.Background(), q, true, true); err == nil {
		t.Fatal("want an error when both sources fail")
	}
	stubTitleSearch(t, fail, none)
	if _, ok, err := FindDOIByTitle(context.Background(), q, true, true); err != nil || ok {
		t.Fatalf("got ok=%v err=%v; an answer from one source is a real no-match", ok, err)
	}
	// Opted out of both: nothing is asked.
	stubTitleSearch(t, nil, nil)
	if _, ok, err := FindDOIByTitle(context.Background(), q, false, false); ok || err != nil {
		t.Fatalf("got ok=%v err=%v; want nothing asked", ok, err)
	}
}

func TestTitleSimilarity(t *testing.T) {
	a := NormalizeTitle(duality)
	if s := titleSimilarity(a, a); s != 1 {
		t.Fatalf("identical = %v", s)
	}
	if s := titleSimilarity(a, NormalizeTitle("The Duality of Technology")); s >= minTitleSimilarity {
		t.Fatalf("truncated title similarity = %v; want below the bar", s)
	}
}
