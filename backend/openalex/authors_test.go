package openalex

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMatchAuthorName(t *testing.T) {
	paper := [][]string{
		{"Wei Zhang", "Zhang, Wei"},
		{"Élodie Dupont-Martin", "E. Dupont-Martin"},
		{"Wen Zhang", "Wen Zhang"},
		{"John P. Smith", "J. P. Smith"},
	}
	cases := []struct {
		name string
		want int
	}{
		{"Wei Zhang", 0},
		{"wei  zhang", 0},
		{"Zhang, Wei", 0},
		{"Zhang Wei", 0},            // family-first without the comma
		{"Elodie Dupont Martin", 1}, // accents and hyphen do not matter
		{"Wen Zhang", 2},
		{"J. Smith", 3},
		{"John Smith", 3},
		{"W. Zhang", -1}, // fits both Wei and Wen: no answer rather than a guess
		{"Li Zhang", -1},
		{"Zhang", -1},
		{"", -1},
	}
	for _, tc := range cases {
		if got := matchAuthorName(tc.name, paper); got != tc.want {
			t.Errorf("matchAuthorName(%q) = %d, want %d", tc.name, got, tc.want)
		}
	}
}

func TestResolveAuthor(t *testing.T) {
	var gotPath, gotSelect string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotSelect = r.URL.Query().Get("select")
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"authorships":[
			{"author":{"id":"https://openalex.org/A111","display_name":"Li Zhang"},"raw_author_name":"Li Zhang"},
			{"author":{"id":"https://openalex.org/A5023888391","display_name":"Wei Zhang","orcid":"https://orcid.org/0000-0002-1825-0097"},
			 "raw_author_name":"W. Zhang","institutions":[{"display_name":"ETH Zurich"},{"display_name":"Other"}]}
		]}`))
	}))
	defer srv.Close()
	baseURL = srv.URL
	c := newTestClient(srv)

	got, err := c.ResolveAuthor(context.Background(), "https://doi.org/10.1145/3065386", "Wei Zhang")
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || got.ID != "A5023888391" || got.Name != "Wei Zhang" || got.ORCID != "0000-0002-1825-0097" || got.Affiliation != "ETH Zurich" {
		t.Fatalf("unexpected author: %+v", got)
	}
	if gotPath != "/works/doi:10.1145/3065386" || gotSelect != "authorships" {
		t.Errorf("request = %s select=%s", gotPath, gotSelect)
	}

	// A name nobody on the paper carries resolves to nothing, not to an error.
	if got, err := c.ResolveAuthor(context.Background(), "10.1145/3065386", "Ada Lovelace"); err != nil || got != nil {
		t.Errorf("unknown name: got %+v, %v", got, err)
	}
	if _, err := c.ResolveAuthor(context.Background(), "not-a-doi", "Wei Zhang"); err == nil {
		t.Error("expected an error for a malformed DOI")
	}
}

func TestResolveAuthorUnknownPaper(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer srv.Close()
	baseURL = srv.URL
	c := newTestClient(srv)
	if got, err := c.ResolveAuthor(context.Background(), "10.1145/3065386", "Wei Zhang"); err != nil || got != nil {
		t.Errorf("got %+v, %v", got, err)
	}
}

func TestWorksByAuthor(t *testing.T) {
	var q map[string][]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q = r.URL.Query()
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"meta":{"count":57},"results":[
			{"doi":"https://doi.org/10.1/ABC","title":" A paper ","publication_year":2021,"type":"article","cited_by_count":12,
			 "authorships":[{"author":{"display_name":"Wei Zhang"}},{"author":{"display_name":"Ada Lovelace"}}],
			 "primary_location":{"source":{"display_name":"NeurIPS"}}},
			{"doi":"","title":"No DOI"}
		]}`))
	}))
	defer srv.Close()
	baseURL = srv.URL
	c := newTestClient(srv)

	works, total, err := c.WorksByAuthor(context.Background(), "A5023888391", 40, 20)
	if err != nil {
		t.Fatal(err)
	}
	if total != 57 || len(works) != 1 {
		t.Fatalf("total=%d works=%+v", total, works)
	}
	w := works[0]
	if w.DOI != "10.1/abc" || w.Title != "A paper" || w.Year != 2021 || w.Venue != "NeurIPS" || w.CitedByCount != 12 || strings.Join(w.Authors, "|") != "Wei Zhang|Ada Lovelace" {
		t.Errorf("unexpected work: %+v", w)
	}
	if q["filter"][0] != "author.id:A5023888391,has_doi:true" || q["page"][0] != "3" || q["per_page"][0] != "20" || q["sort"][0] != "cited_by_count:desc" {
		t.Errorf("unexpected query: %v", q)
	}

	if _, _, err := c.WorksByAuthor(context.Background(), "A1,has_doi:false", 0, 20); err == nil {
		t.Error("expected an error for a malformed author id")
	}
}
