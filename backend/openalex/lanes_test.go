package openalex

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWorksCitingAnyReportsWhichItCites(t *testing.T) {
	var gotFilter, gotSort string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotFilter, gotSort = r.URL.Query().Get("filter"), r.URL.Query().Get("sort")
		w.Write([]byte(`{"meta":{"next_cursor":null},"results":[
			{"id":"https://openalex.org/W5","doi":"https://doi.org/10.1/A","title":"A",
			 "referenced_works":["https://openalex.org/W1","https://openalex.org/W7","https://openalex.org/W2"]},
			{"doi":null,"title":"No DOI","referenced_works":["https://openalex.org/W1"]}
		]}`))
	}))
	defer srv.Close()
	baseURL = srv.URL
	c := newTestClient(srv)

	got, err := c.WorksCitingAny(context.Background(), []string{"W1", "W2"}, "2024-01-01", 10)
	if err != nil {
		t.Fatal(err)
	}
	if gotFilter != "cites:W1|W2,from_publication_date:2024-01-01" || gotSort != "publication_date:desc" {
		t.Errorf("filter=%q sort=%q", gotFilter, gotSort)
	}
	if len(got) != 1 || got[0].DOI != "10.1/a" || got[0].ID != "W5" || strings.Join(got[0].Cites, ",") != "W1,W2" {
		t.Errorf("got %+v", got)
	}
}

func TestRelatedWorkIDs(t *testing.T) {
	var gotFilter string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotFilter = r.URL.Query().Get("filter")
		w.Write([]byte(`{"results":[{"doi":"https://doi.org/10.1234/x","related_works":["https://openalex.org/W8","https://openalex.org/W9"]}]}`))
	}))
	defer srv.Close()
	baseURL = srv.URL
	c := newTestClient(srv)

	got, err := c.RelatedWorkIDs(context.Background(), []string{"10.1234/X", "bad doi"})
	if err != nil {
		t.Fatal(err)
	}
	if gotFilter != "doi:10.1234/x" {
		t.Errorf("filter = %q", gotFilter)
	}
	if strings.Join(got["10.1234/x"], ",") != "W8,W9" {
		t.Errorf("got %v", got)
	}
}

// TestSearchRecentWorksRequestShape pins the topic-watch search: full-text
// search bounded by publication date, sorted by relevance, one page of up to
// 200, with abstracts rebuilt, and works without a DOI or that are front
// matter dropped.
func TestSearchRecentWorksRequestShape(t *testing.T) {
	var got map[string]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		got = map[string]string{"search": q.Get("search"), "filter": q.Get("filter"), "sort": q.Get("sort"),
			"per_page": q.Get("per_page"), "select": q.Get("select")}
		w.Write([]byte(`{"results":[
			{"id":"https://openalex.org/W9","doi":"https://doi.org/10.1/SEG","title":"Open-vocabulary segmentation",
			 "publication_year":2026,"publication_date":"2026-03-02","type":"article","relevance_score":41.5,
			 "abstract_inverted_index":{"We":[0],"segment":[1],"scenes":[2]}},
			{"doi":"https://doi.org/10.1/front","title":"Front matter","type":"paratext","relevance_score":40},
			{"doi":null,"title":"No DOI","type":"article","relevance_score":39}
		]}`))
	}))
	defer srv.Close()
	baseURL = srv.URL
	c := newTestClient(srv)

	res, err := c.SearchRecentWorks(context.Background(), "  open-vocabulary 3D segmentation ", "2025-11-01", 500)
	if err != nil {
		t.Fatal(err)
	}
	if got["search"] != "open-vocabulary 3D segmentation" || got["filter"] != "from_publication_date:2025-11-01" ||
		got["sort"] != "relevance_score:desc" || got["per_page"] != "200" {
		t.Errorf("request = %v", got)
	}
	for _, f := range []string{"abstract_inverted_index", "publication_date", "relevance_score", "type"} {
		if !strings.Contains(got["select"], f) {
			t.Errorf("select %q lacks %s", got["select"], f)
		}
	}
	if len(res) != 1 {
		t.Fatalf("got %d results: %+v", len(res), res)
	}
	m := res[0]
	if m.DOI != "10.1/seg" || m.Abstract != "We segment scenes" || m.PubDate != "2026-03-02" || m.Score != 41.5 || m.PubYear != "2026" {
		t.Errorf("match = %+v", m)
	}
	if _, err := c.SearchRecentWorks(context.Background(), " ", "", 10); err == nil {
		t.Error("an empty query was sent")
	}
}
