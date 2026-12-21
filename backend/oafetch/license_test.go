package oafetch

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"golang.org/x/time/rate"
)

func TestNormalizeLicense(t *testing.T) {
	cases := map[string]string{
		"":                      "",
		"cc-by":                 LicenseCCBY,
		"CC BY 4.0":             LicenseCCBY,
		"cc_by":                 LicenseCCBY,
		"cc-by-sa":              LicenseCCBYSA,
		"cc_by_nc_nd":           LicenseCCBYNCND,
		"cc-by-nc-sa":           LicenseCCBYNCSA,
		"cc_by_nd":              LicenseCCBYND,
		"cc-by-nc":              LicenseCCBYNC,
		"cc0":                   LicenseCC0,
		"CC0-1.0":               LicenseCC0,
		"public-domain":         LicensePublicDomain,
		"cc_no":                 LicenseAllRightsReserved,
		"publisher-specific-oa": LicensePublisherSpecific,
		"implied-oa":            LicenseImpliedOA,
		"acs-specific: authorchoice/editors choice usage agreement": LicensePublisherSpecific,
		"http://creativecommons.org/licenses/by/4.0/":               LicenseCCBY,
		"http://creativecommons.org/licenses/by-nc-sa/4.0/":         LicenseCCBYNCSA,
		"http://creativecommons.org/licenses/by-sa/4.0/":            LicenseCCBYSA,
		"http://creativecommons.org/publicdomain/zero/1.0/":         LicenseCC0,
		"http://creativecommons.org/publicdomain/mark/1.0/":         LicensePublicDomain,
		"http://arxiv.org/licenses/nonexclusive-distrib/1.0/":       LicenseArxivNonexclusive,
		"http://arxiv.org/licenses/assumed-1991-2003/":              LicenseArxivAssumed,
		"https://www.elsevier.com/tdm/userlicense/1.0/":             LicenseOther,
	}
	for in, want := range cases {
		if got := NormalizeLicense(in); got != want {
			t.Errorf("NormalizeLicense(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPermissive(t *testing.T) {
	for _, id := range []string{LicenseCC0, LicensePublicDomain, LicenseCCBY, LicenseCCBYSA} {
		if !Permissive(id) {
			t.Errorf("%s should be permissive", id)
		}
	}
	for _, id := range []string{"", LicenseCCBYNC, LicenseCCBYND, LicenseCCBYNCSA, LicenseCCBYNCND,
		LicenseArxivNonexclusive, LicenseArxivAssumed, LicensePublisherSpecific, LicenseImpliedOA,
		LicenseAllRightsReserved, LicenseOther} {
		if Permissive(id) {
			t.Errorf("%q should not be permissive", id)
		}
	}
}

// fakeSources serves arXiv's OAI-PMH and bioRxiv's API from one test server
// and points the lookups at it.
func fakeSources(t *testing.T, h http.HandlerFunc) {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	oldOAI, oldBio, oldClient, oldRate := arxivOAIBase, biorxivAPIBase, lookupClient, defaultRate
	arxivOAIBase, biorxivAPIBase, lookupClient, defaultRate = srv.URL+"/oai2", srv.URL+"/details/", srv.Client(), rate.Inf
	limiters = map[string]*rate.Limiter{}
	resetLicenseCache()
	t.Cleanup(func() {
		arxivOAIBase, biorxivAPIBase, lookupClient, defaultRate = oldOAI, oldBio, oldClient, oldRate
		limiters = map[string]*rate.Limiter{}
		resetLicenseCache()
	})
}

func TestArxivLicense(t *testing.T) {
	var calls int
	fakeSources(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		id := strings.TrimPrefix(r.URL.Query().Get("identifier"), "oai:arXiv.org:")
		switch id {
		case "2101.00001":
			w.Write([]byte(fmtRecord(id, "<license>http://creativecommons.org/licenses/by/4.0/</license>")))
		case "1706.03762":
			w.Write([]byte(fmtRecord(id, "<license>http://arxiv.org/licenses/nonexclusive-distrib/1.0/</license>")))
		case "hep-th/9901001":
			w.Write([]byte(fmtRecord(id, "")))
		case "9999.99999":
			w.Write([]byte(`<OAI-PMH><error code="idDoesNotExist">no</error></OAI-PMH>`))
		default:
			w.WriteHeader(http.StatusInternalServerError)
		}
	})
	ctx := context.Background()

	lic, err := ArxivLicense(ctx, "2101.00001v2")
	if err != nil || lic.ID != LicenseCCBY || lic.Source != "arxiv" || !lic.Permissive() {
		t.Errorf("CC BY paper: %+v %v", lic, err)
	}
	if _, err := ArxivLicense(ctx, "2101.00001"); err != nil || calls != 1 {
		t.Errorf("second lookup should be cached: calls=%d err=%v", calls, err)
	}
	if lic, _ := ArxivLicense(ctx, "1706.03762"); lic.ID != LicenseArxivNonexclusive || lic.Permissive() {
		t.Errorf("default licence: %+v", lic)
	}
	if lic, _ := ArxivLicense(ctx, "hep-th/9901001"); lic.ID != LicenseArxivNonexclusive {
		t.Errorf("no <license> means arXiv's default: %+v", lic)
	}
	if lic, err := ArxivLicense(ctx, "9999.99999"); err != nil || lic.ID != "" || lic.Source != "" {
		t.Errorf("unknown id: %+v %v", lic, err)
	}
	if _, err := ArxivLicense(ctx, "1111.11111"); !errors.Is(err, ErrLicenseLookup) {
		t.Errorf("server error should be ErrLicenseLookup, got %v", err)
	}
}

func fmtRecord(id, license string) string {
	return strings.NewReplacer("{id}", id, "{lic}", license).Replace(`<?xml version="1.0" encoding="UTF-8"?>
<OAI-PMH xmlns="http://www.openarchives.org/OAI/2.0/">
<GetRecord><record><header><identifier>oai:arXiv.org:{id}</identifier></header>
<metadata><arXiv xmlns="http://arxiv.org/OAI/arXiv/"><id>{id}</id>{lic}<title>T</title></arXiv></metadata>
</record></GetRecord></OAI-PMH>`)
}

func TestCheckImportable(t *testing.T) {
	fakeSources(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/oai2"):
			id := strings.TrimPrefix(r.URL.Query().Get("identifier"), "oai:arXiv.org:")
			if id == "2101.00001" {
				w.Write([]byte(fmtRecord(id, "<license>http://creativecommons.org/licenses/by-sa/4.0/</license>")))
			} else {
				w.Write([]byte(fmtRecord(id, "")))
			}
		case r.URL.Path == "/details/biorxiv/10.1101/2020.03.22.002386/na/json":
			w.Write([]byte(`{"collection":[{"version":"1","license":"cc_by"},{"version":"2","license":"cc_by_nc_nd"}]}`))
		case r.URL.Path == "/details/medrxiv/10.1101/2021.01.01.21249100/na/json":
			w.Write([]byte(`{"collection":[{"version":"1","license":"cc_by"}]}`))
		default:
			http.NotFound(w, r)
		}
	})
	ctx := context.Background()

	if lic, err := CheckImportable(ctx, "https://arxiv.org/pdf/2101.00001"); err != nil || lic.ID != LicenseCCBYSA {
		t.Errorf("CC BY-SA arXiv paper should be importable: %+v %v", lic, err)
	}
	_, err := CheckImportable(ctx, "https://arxiv.org/pdf/1706.03762v7")
	var restricted *RestrictedError
	if !errors.As(err, &restricted) {
		t.Fatalf("arXiv default licence should be refused, got %v", err)
	}
	if restricted.LandingURL != "https://arxiv.org/abs/1706.03762" || restricted.License.ID != LicenseArxivNonexclusive {
		t.Errorf("refusal = %+v", restricted)
	}
	// The latest version's licence is the one that counts.
	if _, err := CheckImportable(ctx, "https://www.biorxiv.org/content/10.1101/2020.03.22.002386v2.full.pdf"); !errors.As(err, &restricted) {
		t.Errorf("CC BY-NC-ND bioRxiv preprint should be refused, got %v", err)
	} else if restricted.LandingURL != "https://doi.org/10.1101/2020.03.22.002386" {
		t.Errorf("landing = %q", restricted.LandingURL)
	}
	if lic, err := CheckImportable(ctx, "https://www.medrxiv.org/content/10.1101/2021.01.01.21249100v1.full.pdf"); err != nil || lic.Source != "medrxiv" {
		t.Errorf("CC BY medRxiv preprint should be importable: %+v %v", lic, err)
	}
	// A URL that names no paper has no licence to show, so it is refused.
	if _, err := CheckImportable(ctx, "https://arxiv.org/list/cs.LG/recent"); !errors.As(err, &restricted) {
		t.Errorf("unidentifiable URL should be refused, got %v", err)
	}
	if _, err := CheckImportable(ctx, "https://publisher.example/paper.pdf"); err == nil || errors.As(err, &restricted) {
		t.Errorf("a non-import host is not a licence question, got %v", err)
	}
	// The licence checked is that of the paper the path names, never an id
	// elsewhere in the URL: these download a paper with arXiv's default
	// licence, so they are refused whatever the rest of the URL says.
	for _, u := range []string{
		"https://arxiv.org/pdf/1706.03762?x=arxiv:2101.00001",
		"https://arxiv.org/pdf/1706.03762#2101.00001",
		"https://arxiv.org/pdf/1706.03762/2101.00001",
		"https://arxiv.org/pdf/2101.00001/../1706.03762",
		"https://arxiv.org/pdf/cs/0101001?x=arxiv:2101.00001",
		"https://2101.00001@arxiv.org/pdf/1706.03762",
		"https://arxiv:2101.00001@arxiv.org/pdf/1706.03762",
	} {
		if lic, err := CheckImportable(ctx, u); err == nil {
			t.Errorf("%s: should be refused, got %+v", u, lic)
		}
	}
	if lic, err := CheckImportable(ctx, "https://arxiv.org/abs/2101.00001v2"); err != nil || lic.ID != LicenseCCBYSA {
		t.Errorf("abs page with a version: %+v %v", lic, err)
	}
	if lic, err := CheckImportable(ctx, "https://arxiv.org/pdf/2101.00001v2.pdf"); err != nil || lic.ID != LicenseCCBYSA {
		t.Errorf("pdf with a version and extension: %+v %v", lic, err)
	}
	if lic, err := WorkLicense(ctx, "", "", "https://arxiv.org/list/cs.LG?x=arxiv:2101.00001"); err != nil || lic.Source != "" {
		t.Errorf("an arXiv URL naming no paper has no licence, got %+v %v", lic, err)
	}
	// Download refuses before fetching anything.
	if _, _, err := Download(ctx, "https://arxiv.org/pdf/1706.03762"); !errors.As(err, &restricted) {
		t.Errorf("Download should refuse a restricted copy, got %v", err)
	}
}

func TestWorkLicenseUnpaywall(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/10.1145/1"):
			// Gold open access: the publisher's own copy is CC BY.
			w.Write([]byte(`{"is_oa":true,
				"best_oa_location":{"url_for_pdf":"https://publisher.example/p.pdf","license":"cc-by","host_type":"publisher","version":"publishedVersion"},
				"oa_locations":[]}`))
		case strings.HasSuffix(r.URL.Path, "/10.1109/2"):
			// Paywalled at the publisher, CC BY preprint in a repository.
			w.Write([]byte(`{"is_oa":true,
				"best_oa_location":{"url_for_pdf":"https://repo.example/p.pdf","license":"cc-by","host_type":"repository","version":"submittedVersion"},
				"oa_locations":[{"url_for_pdf":"https://repo.example/p.pdf","license":"cc-by","host_type":"repository","version":"submittedVersion"}]}`))
		case strings.HasSuffix(r.URL.Path, "/10.1109/3"):
			// The publisher's free copy is not the best location, and its licence
			// is not permissive.
			w.Write([]byte(`{"is_oa":true,
				"best_oa_location":{"url_for_pdf":"https://repo.example/p.pdf","license":"cc-by","host_type":"repository","version":"acceptedVersion"},
				"oa_locations":[{"url_for_pdf":"https://repo.example/p.pdf","license":"cc-by","host_type":"repository","version":"acceptedVersion"},
					{"url_for_pdf":"https://publisher.example/p.pdf","license":"publisher-specific-oa","host_type":"publisher","version":"publishedVersion"}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	oldBase, oldClient := unpaywallBase, lookupClient
	unpaywallBase, lookupClient = srv.URL+"/", srv.Client()
	resetLicenseCache()
	defer func() { unpaywallBase, lookupClient = oldBase, oldClient; resetLicenseCache() }()

	lic, err := WorkLicense(context.Background(), "10.1145/1", "", "")
	if err != nil || lic.ID != LicenseCCBY || lic.Source != "unpaywall" {
		t.Errorf("got %+v %v", lic, err)
	}
	// A preprint's licence does not carry over to the publisher's file, even
	// when the paper was saved from the publisher's page.
	if lic, err := WorkLicense(context.Background(), "10.1109/2", "", "https://ieeexplore.ieee.org/document/2"); err != nil || lic != (License{}) {
		t.Errorf("repository preprint licence leaked onto the published version: %+v %v", lic, err)
	}
	if lic, err := WorkLicense(context.Background(), "10.1109/3", "", ""); err != nil || lic.ID != LicensePublisherSpecific {
		t.Errorf("publisher copy's licence should win: %+v %v", lic, err)
	}
	if lic, err := WorkLicense(context.Background(), "", "", ""); err != nil || lic != (License{}) {
		t.Errorf("nothing to look up: %+v %v", lic, err)
	}
}
