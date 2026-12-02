package oafetch

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestArxivID(t *testing.T) {
	cases := map[string]string{
		"http://arxiv.org/abs/1706.03762v7":  "1706.03762",
		"https://arxiv.org/pdf/2101.00001":   "2101.00001",
		"arXiv:2310.12345":                   "2310.12345",
		"10.48550/arXiv.2101.00001":          "2101.00001",
		"https://arxiv.org/abs/cs/0101001v1": "cs/0101001",
		"10.1145/3243734.3243790":            "",
		"pages 1234.56789":                   "",
		"":                                   "",
	}
	for in, want := range cases {
		if got := ArxivID(in); got != want {
			t.Errorf("ArxivID(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPDFURLArxivNeedsNoLookup(t *testing.T) {
	if got := PDFURL(context.Background(), "10.48550/arXiv.2101.00001", "", false); got != "https://arxiv.org/pdf/2101.00001" {
		t.Errorf("got %q", got)
	}
	if got := PDFURL(context.Background(), "10.1145/1", "", false); got != "" {
		t.Errorf("Unpaywall off should find nothing for a non-arXiv DOI, got %q", got)
	}
}

func TestLookupPrefersAnImportableLocation(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"is_oa":true,
			"best_oa_location":{"url_for_pdf":"https://publisher.example/paper.pdf","url_for_landing_page":"https://publisher.example/paper"},
			"oa_locations":[
				{"url_for_pdf":"https://publisher.example/paper.pdf"},
				{"url_for_pdf":"https://arxiv.org/pdf/2101.00001","url_for_landing_page":"https://arxiv.org/abs/2101.00001"}
			]}`))
	}))
	defer srv.Close()
	oldBase, oldClient := unpaywallBase, lookupClient
	unpaywallBase, lookupClient = srv.URL+"/", srv.Client()
	defer func() { unpaywallBase, lookupClient = oldBase, oldClient }()

	loc, err := Lookup(context.Background(), "10.1/x")
	if err != nil {
		t.Fatal(err)
	}
	if loc.PDFURL == nil || *loc.PDFURL != "https://arxiv.org/pdf/2101.00001" {
		t.Errorf("PDFURL = %v", loc.PDFURL)
	}
	if got := PDFURL(context.Background(), "10.1/x", "", true); got != "https://arxiv.org/pdf/2101.00001" {
		t.Errorf("PDFURL() = %q", got)
	}
}

func TestLookupUnknownDOI(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) }))
	defer srv.Close()
	oldBase, oldClient := unpaywallBase, lookupClient
	unpaywallBase, lookupClient = srv.URL+"/", srv.Client()
	defer func() { unpaywallBase, lookupClient = oldBase, oldClient }()
	loc, err := Lookup(context.Background(), "10.1/none")
	if err != nil || loc.IsOA || loc.PDFURL != nil {
		t.Errorf("loc=%+v err=%v", loc, err)
	}
}

// An arXiv DOI resolves to arXiv without asking Unpaywall, which does not
// know every arXiv DOI and used to leave such picks saying "No PDF".
func TestResolveArxivDOISkipsUnpaywall(t *testing.T) {
	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		http.NotFound(w, r)
	}))
	defer srv.Close()
	oldBase, oldClient := unpaywallBase, lookupClient
	unpaywallBase, lookupClient = srv.URL+"/", srv.Client()
	defer func() { unpaywallBase, lookupClient = oldBase, oldClient }()

	loc, err := Resolve(context.Background(), "10.48550/arxiv.2510.17276")
	if err != nil {
		t.Fatal(err)
	}
	if called {
		t.Error("Unpaywall was asked about an arXiv DOI")
	}
	if !loc.IsOA || loc.PDFURL == nil || *loc.PDFURL != "https://arxiv.org/pdf/2510.17276" {
		t.Errorf("PDFURL = %v, IsOA = %v", loc.PDFURL, loc.IsOA)
	}
	if loc.LandingURL == nil || *loc.LandingURL != "https://arxiv.org/abs/2510.17276" {
		t.Errorf("LandingURL = %v", loc.LandingURL)
	}

	// Any other DOI still goes to Unpaywall.
	loc, err = Resolve(context.Background(), "10.1145/1")
	if err != nil || !called || loc.PDFURL != nil {
		t.Errorf("non-arXiv DOI: called=%v loc=%+v err=%v", called, loc, err)
	}
}

func TestLookupWithoutContactEmailSkipsUnpaywall(t *testing.T) {
	t.Setenv("CONTACT_EMAIL", "")
	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called = true }))
	defer srv.Close()
	old := unpaywallBase
	unpaywallBase = srv.URL + "/"
	defer func() { unpaywallBase = old }()

	loc, err := Lookup(context.Background(), "10.1000/xyz")
	if err != nil || called || loc.IsOA {
		t.Fatalf("called=%v loc=%+v err=%v", called, loc, err)
	}
}
