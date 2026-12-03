package openalex

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

func newTestClient(srv *httptest.Server) *Client {
	c := NewClient()
	c.http = srv.Client()
	return c
}

func TestNormalizeDOI(t *testing.T) {
	cases := map[string]string{
		"https://doi.org/10.1145/3065386": "10.1145/3065386",
		"http://doi.org/10.1145/3065386":  "10.1145/3065386",
		"doi:10.1145/3065386":             "10.1145/3065386",
		"10.1145/3065386":                 "10.1145/3065386",
		"10.1145/3065386 ":                "10.1145/3065386",
		"HTTPS://DOI.ORG/10.1145/AbC":     "10.1145/abc",
	}
	for in, want := range cases {
		if got := normalizeDOI(in); got != want {
			t.Errorf("normalizeDOI(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestReconstructAbstract(t *testing.T) {
	inv := map[string][]int{
		"We":      {0},
		"trained": {1},
		"a":       {2, 5},
		"deep":    {3},
		"net":     {4},
		"model":   {6},
	}
	got := reconstructAbstract(inv)
	want := "We trained a deep net a model"
	if got != want {
		t.Errorf("reconstructAbstract = %q, want %q", got, want)
	}
	if reconstructAbstract(nil) != "" {
		t.Error("expected empty abstract for nil index")
	}
}

func TestEnrichByDOIs(t *testing.T) {
	var gotFilter, gotSelect, gotKey string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotFilter = r.URL.Query().Get("filter")
		gotSelect = r.URL.Query().Get("select")
		gotKey = r.URL.Query().Get("api_key")
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"results":[
			{"doi":"https://doi.org/10.1145/3065386","cited_by_count":75708,
			 "title":"ImageNet Classification","publication_year":2012,
			 "authorships":[{"author":{"display_name":"Alex Krizhevsky"}},{"author":{"display_name":"Geoffrey Hinton"}}],
			 "primary_location":{"source":{"display_name":"NeurIPS"}},
			 "abstract_inverted_index":{"Deep":[0],"nets":[1]},
			 "topics":[{"display_name":"A"},{"display_name":"B"},{"display_name":"C"},{"display_name":"D"}],
			 "open_access":{"oa_url":"http://example.com/x.pdf"}}
		]}`))
	}))
	defer srv.Close()

	baseURL = srv.URL
	t.Setenv("OPENALEX_API_KEY", "secret-key")

	c := newTestClient(srv)
	// Mixed-case + URL-form input, plus an invalid DOI that must be skipped.
	got, err := c.EnrichByDOIs(context.Background(), []string{
		"https://doi.org/10.1145/3065386", "not-a-doi", "10.1145/3065386",
	})
	if err != nil {
		t.Fatalf("EnrichByDOIs: %v", err)
	}

	w, ok := got["10.1145/3065386"]
	if !ok {
		t.Fatalf("expected enrichment keyed by bare lower-case DOI, got %v", got)
	}
	if w.Title != "ImageNet Classification" {
		t.Errorf("title = %q, want %q", w.Title, "ImageNet Classification")
	}
	if w.Authors != "Alex Krizhevsky; Geoffrey Hinton" {
		t.Errorf("authors = %q, want %q", w.Authors, "Alex Krizhevsky; Geoffrey Hinton")
	}
	if w.PubYear != "2012" {
		t.Errorf("pub_year = %q, want %q", w.PubYear, "2012")
	}
	if w.Venue != "NeurIPS" {
		t.Errorf("venue = %q, want %q", w.Venue, "NeurIPS")
	}
	if w.Abstract != "Deep nets" {
		t.Errorf("abstract = %q, want %q", w.Abstract, "Deep nets")
	}
	if w.CitedByCount != 75708 {
		t.Errorf("cited_by_count = %d, want 75708", w.CitedByCount)
	}
	if len(w.Topics) != 3 {
		t.Errorf("topics capped to 3, got %v", w.Topics)
	}
	if w.OAURL != "http://example.com/x.pdf" {
		t.Errorf("oa_url = %q", w.OAURL)
	}

	// The duplicate/invalid DOIs collapse to a single filter value.
	if gotFilter != "doi:10.1145/3065386" {
		t.Errorf("filter = %q, want %q", gotFilter, "doi:10.1145/3065386")
	}
	if !strings.Contains(gotSelect, "abstract_inverted_index") {
		t.Errorf("select missing fields: %q", gotSelect)
	}
	if gotKey != "secret-key" {
		t.Errorf("api_key not forwarded, got %q", gotKey)
	}
}

func TestEnrichByDOIsEmpty(t *testing.T) {
	c := NewClient()
	got, err := c.EnrichByDOIs(context.Background(), []string{"garbage", ""})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got) != 0 {
		t.Errorf("expected empty map, got %v", got)
	}
}

func TestGetCitingWorks(t *testing.T) {
	var gotResolvePath, gotFilter, gotPerPage string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		// Step 1: resolve the DOI to an OpenAlex work id + count.
		if strings.HasPrefix(r.URL.Path, "/works/doi:") {
			gotResolvePath = r.URL.Path
			w.Write([]byte(`{"id":"https://openalex.org/W100","cited_by_count":2}`))
			return
		}
		// Step 2: list the works that cite it.
		gotFilter = r.URL.Query().Get("filter")
		gotPerPage = r.URL.Query().Get("per_page")
		w.Write([]byte(`{"meta":{"next_cursor":null},"results":[
			{"doi":"https://doi.org/10.1/aaa","title":"Citer One","publication_year":2024,
			 "authorships":[{"author":{"display_name":"Ada Lovelace"}},{"author":{"display_name":"Alan Turing"}}],
			 "primary_location":{"source":{"display_name":"NeurIPS"}}},
			{"doi":null,"title":"No DOI citer","publication_year":2023,"authorships":[],"primary_location":{"source":{"display_name":"arXiv"}}},
			{"doi":"https://doi.org/10.1/bbb","title":"Citer Two","publication_year":2025,
			 "authorships":[{"author":{"display_name":"Grace Hopper"}}],
			 "primary_location":{"source":{"display_name":"ICML"}}}
		]}`))
	}))
	defer srv.Close()

	baseURL = srv.URL
	c := newTestClient(srv)

	works, err := c.GetCitingWorks(context.Background(), "https://doi.org/10.1145/3065386", 50)
	if err != nil {
		t.Fatalf("GetCitingWorks: %v", err)
	}

	// The DOI is normalized to its bare form before resolution.
	if gotResolvePath != "/works/doi:10.1145/3065386" {
		t.Errorf("resolve path = %q", gotResolvePath)
	}
	// The citing list filters by the bare OpenAlex work id.
	if gotFilter != "cites:W100" {
		t.Errorf("filter = %q, want cites:W100", gotFilter)
	}
	if gotPerPage != "50" {
		t.Errorf("per_page = %q, want 50", gotPerPage)
	}

	// The DOI-less citer is dropped; the two with DOIs survive in order.
	if len(works) != 2 {
		t.Fatalf("got %d works, want 2: %+v", len(works), works)
	}
	if works[0].DOI != "10.1/aaa" || works[0].Title != "Citer One" {
		t.Errorf("works[0] = %+v", works[0])
	}
	if works[0].Authors != "Ada Lovelace; Alan Turing" {
		t.Errorf("works[0].Authors = %q", works[0].Authors)
	}
	if works[0].PubYear != "2024" || works[0].Venue != "NeurIPS" {
		t.Errorf("works[0] year/venue = %q/%q", works[0].PubYear, works[0].Venue)
	}
	if works[1].DOI != "10.1/bbb" || works[1].Authors != "Grace Hopper" {
		t.Errorf("works[1] = %+v", works[1])
	}
}

func TestGetCitingWorksNotFound(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()
	baseURL = srv.URL
	c := newTestClient(srv)

	works, err := c.GetCitingWorks(context.Background(), "10.1234/missing", 50)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(works) != 0 {
		t.Errorf("expected no works for unknown DOI, got %v", works)
	}
}

func TestGetCitingWorksNoCiters(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"id":"https://openalex.org/W100","cited_by_count":0}`))
	}))
	defer srv.Close()
	baseURL = srv.URL
	c := newTestClient(srv)

	works, err := c.GetCitingWorks(context.Background(), "10.1234/uncited", 50)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(works) != 0 {
		t.Errorf("expected no works for an uncited paper, got %v", works)
	}
}

func TestGetReferencedWorks(t *testing.T) {
	var gotResolveSelect, gotFilter, gotSelect, gotPerPage string
	var listCalls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		// Step 1: read the work's own reference list — bare OpenAlex IDs.
		if strings.HasPrefix(r.URL.Path, "/works/doi:") {
			gotResolveSelect = r.URL.Query().Get("select")
			w.Write([]byte(`{"referenced_works":[
				"https://openalex.org/W1",
				"https://openalex.org/W2",
				"https://openalex.org/W1",
				""
			]}`))
			return
		}
		// Step 2: resolve those IDs to bibliographic records.
		listCalls++
		gotFilter = r.URL.Query().Get("filter")
		gotSelect = r.URL.Query().Get("select")
		gotPerPage = r.URL.Query().Get("per_page")
		w.Write([]byte(`{"results":[
			{"doi":"https://doi.org/10.1/AAA","title":"Ref One","publication_year":2015,
			 "authorships":[{"author":{"display_name":"Ada Lovelace"}},{"author":{"display_name":"Alan Turing"}}],
			 "primary_location":{"source":{"display_name":"NeurIPS"}}},
			{"doi":null,"title":"Reference with no DOI","publication_year":2016,"authorships":[],"primary_location":{"source":{"display_name":"arXiv"}}}
		]}`))
	}))
	defer srv.Close()

	baseURL = srv.URL
	c := newTestClient(srv)

	refs, err := c.GetReferencedWorks(context.Background(), "https://doi.org/10.1145/3065386", 50)
	if err != nil {
		t.Fatalf("GetReferencedWorks: %v", err)
	}

	// The reference list lives on the work object, not behind a filter.
	if gotResolveSelect != "referenced_works" {
		t.Errorf("resolve select = %q, want referenced_works", gotResolveSelect)
	}
	// The duplicate and the empty entry collapse, so one batch of two IDs.
	if gotFilter != "ids.openalex:W1|W2" {
		t.Errorf("filter = %q, want ids.openalex:W1|W2", gotFilter)
	}
	if gotPerPage != "2" {
		t.Errorf("per_page = %q, want 2", gotPerPage)
	}
	if !strings.Contains(gotSelect, "authorships") || strings.Contains(gotSelect, "abstract_inverted_index") {
		t.Errorf("select = %q, want the lean related-work projection", gotSelect)
	}
	if listCalls != 1 {
		t.Errorf("listCalls = %d, want 1 — both IDs fit in one batch", listCalls)
	}

	// The DOI-less reference is dropped; the rest come back normalized.
	if len(refs) != 1 {
		t.Fatalf("got %d references, want 1: %+v", len(refs), refs)
	}
	if refs[0].DOI != "10.1/aaa" || refs[0].Title != "Ref One" {
		t.Errorf("refs[0] = %+v", refs[0])
	}
	if refs[0].Authors != "Ada Lovelace; Alan Turing" || refs[0].PubYear != "2015" || refs[0].Venue != "NeurIPS" {
		t.Errorf("refs[0] metadata = %+v", refs[0])
	}
}

func TestGetReferencedWorksBatchesIDs(t *testing.T) {
	var batches []int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasPrefix(r.URL.Path, "/works/doi:") {
			ids := make([]string, 0, 120)
			for i := 0; i < 120; i++ {
				ids = append(ids, fmt.Sprintf("%q", fmt.Sprintf("https://openalex.org/W%d", i)))
			}
			fmt.Fprintf(w, `{"referenced_works":[%s]}`, strings.Join(ids, ","))
			return
		}
		filter := r.URL.Query().Get("filter")
		ids := strings.Split(strings.TrimPrefix(filter, "ids.openalex:"), "|")
		batches = append(batches, len(ids))
		rows := make([]string, 0, len(ids))
		for i, id := range ids {
			rows = append(rows, fmt.Sprintf(`{"doi":"https://doi.org/10.1/%s-%d","title":"Ref"}`, id, i))
		}
		fmt.Fprintf(w, `{"results":[%s]}`, strings.Join(rows, ","))
	}))
	defer srv.Close()

	baseURL = srv.URL
	c := newTestClient(srv)

	refs, err := c.GetReferencedWorks(context.Background(), "10.1145/3065386", 120)
	if err != nil {
		t.Fatalf("GetReferencedWorks: %v", err)
	}
	// 120 IDs at enrichBatchSize per request: 50 + 50 + 20.
	want := []int{enrichBatchSize, enrichBatchSize, 120 - 2*enrichBatchSize}
	if len(batches) != len(want) {
		t.Fatalf("batches = %v, want %v", batches, want)
	}
	for i := range want {
		if batches[i] != want[i] {
			t.Errorf("batches[%d] = %d, want %d", i, batches[i], want[i])
		}
	}
	if len(refs) != 120 {
		t.Errorf("got %d references, want all 120", len(refs))
	}
}

func TestGetReferencedWorksRespectsLimit(t *testing.T) {
	var gotFilter string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasPrefix(r.URL.Path, "/works/doi:") {
			w.Write([]byte(`{"referenced_works":[
				"https://openalex.org/W1","https://openalex.org/W2","https://openalex.org/W3"
			]}`))
			return
		}
		gotFilter = r.URL.Query().Get("filter")
		w.Write([]byte(`{"results":[
			{"doi":"https://doi.org/10.1/aaa","title":"One"},
			{"doi":"https://doi.org/10.1/bbb","title":"Two"}
		]}`))
	}))
	defer srv.Close()

	baseURL = srv.URL
	c := newTestClient(srv)

	refs, err := c.GetReferencedWorks(context.Background(), "10.1145/3065386", 2)
	if err != nil {
		t.Fatalf("GetReferencedWorks: %v", err)
	}
	// The limit is applied to the ID list, so the third ID is never requested.
	if gotFilter != "ids.openalex:W1|W2" {
		t.Errorf("filter = %q, want the first two IDs only", gotFilter)
	}
	if len(refs) != 2 {
		t.Fatalf("got %d references, want 2: %+v", len(refs), refs)
	}
}

func TestGetReferencedWorksNoReferenceList(t *testing.T) {
	var resolved bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasPrefix(r.URL.Path, "/works/doi:") {
			w.Write([]byte(`{"referenced_works":[]}`))
			return
		}
		resolved = true
		w.Write([]byte(`{"results":[]}`))
	}))
	defer srv.Close()

	baseURL = srv.URL
	c := newTestClient(srv)

	refs, err := c.GetReferencedWorks(context.Background(), "10.1234/norefs", 50)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(refs) != 0 {
		t.Errorf("expected no references, got %v", refs)
	}
	// An empty reference list is the answer — don't spend a second request.
	if resolved {
		t.Error("expected no id-resolution request for a work with no references")
	}
}

func TestGetReferencedWorksNotFound(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()
	baseURL = srv.URL
	c := newTestClient(srv)

	refs, err := c.GetReferencedWorks(context.Background(), "10.1234/missing", 50)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(refs) != 0 {
		t.Errorf("expected no references for an unknown DOI, got %v", refs)
	}
}

// TestGetCitingWorksSplitsCappedBudget pins how a paper with more citers than
// the budget is sampled: mostly the newest, the rest the most cited, with no
// paper counted twice.
func TestGetCitingWorksSplitsCappedBudget(t *testing.T) {
	var sorts []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasPrefix(r.URL.Path, "/works/doi:") {
			w.Write([]byte(`{"id":"https://openalex.org/W100","cited_by_count":5000}`))
			return
		}
		sort := r.URL.Query().Get("sort")
		sorts = append(sorts, sort)
		per, _ := strconv.Atoi(r.URL.Query().Get("per_page"))
		var rows []string
		for i := 0; i < per; i++ {
			prefix := "new"
			if sort == "cited_by_count:desc" {
				prefix = "cited"
				if i == 0 {
					prefix = "new" // the most cited is also among the newest
				}
			}
			rows = append(rows, fmt.Sprintf(`{"doi":"https://doi.org/10.1/%s-%d","title":"T","publication_year":2025}`, prefix, i))
		}
		fmt.Fprintf(w, `{"meta":{"next_cursor":null},"results":[%s]}`, strings.Join(rows, ","))
	}))
	defer srv.Close()
	baseURL = srv.URL
	c := newTestClient(srv)

	works, err := c.GetCitingWorks(context.Background(), "10.1145/3065386", 10)
	if err != nil {
		t.Fatalf("GetCitingWorks: %v", err)
	}
	if len(sorts) != 2 || sorts[0] != "publication_date:desc" || sorts[1] != "cited_by_count:desc" {
		t.Fatalf("sorts = %v, want newest then most cited", sorts)
	}
	if len(works) != 10 {
		t.Fatalf("got %d works, want the full budget of 10", len(works))
	}
	seen := map[string]bool{}
	newest := 0
	for _, w := range works {
		if seen[w.DOI] {
			t.Errorf("duplicate %s", w.DOI)
		}
		seen[w.DOI] = true
		if strings.HasPrefix(w.DOI, "10.1/new-") {
			newest++
		}
	}
	if newest != 6 {
		t.Errorf("newest = %d, want 6 (60%% of the budget)", newest)
	}
}
