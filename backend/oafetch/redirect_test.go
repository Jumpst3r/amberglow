package oafetch

import (
	"net/http"
	"net/url"
	"testing"
)

func TestImportCheckRedirect(t *testing.T) {
	cases := []struct {
		url string
		ok  bool
	}{
		{"https://arxiv.org/pdf/2101.00001", true},
		{"https://export.arxiv.org/pdf/2101.00001", true},
		{"https://www.biorxiv.org/content/x.full.pdf", true},
		{"http://arxiv.org/pdf/2101.00001", true},
		// On the egress allowlist, but not an import host.
		{"https://api.crossref.org/works", false},
		{"https://api.unpaywall.org/v2/x", false},
		{"https://evil.example/x.pdf", false},
		{"https://arxiv.org:8443/pdf/x", false},
		{"ftp://arxiv.org/pdf/x", false},
	}
	for _, tc := range cases {
		u, _ := url.Parse(tc.url)
		err := ImportCheckRedirect(&http.Request{URL: u}, []*http.Request{{}})
		if (err == nil) != tc.ok {
			t.Errorf("%s: err=%v, want ok=%v", tc.url, err, tc.ok)
		}
	}
	u, _ := url.Parse("https://arxiv.org/pdf/x")
	if err := ImportCheckRedirect(&http.Request{URL: u}, make([]*http.Request, 10)); err == nil {
		t.Error("ten redirects: want an error")
	}
}

func TestImportClientRedirectPolicy(t *testing.T) {
	c := ImportClient(0)
	u, _ := url.Parse("https://api.crossref.org/works")
	if c.CheckRedirect == nil || c.CheckRedirect(&http.Request{URL: u}, []*http.Request{{}}) == nil {
		t.Fatal("ImportClient follows a redirect off the import hosts")
	}
}
