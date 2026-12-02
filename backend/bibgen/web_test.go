package bibgen

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Jumpst3r/amberglow/backend/db"
)

func TestParseDate(t *testing.T) {
	cases := map[string]string{
		"":                          "",
		"2015":                      "2015",
		"2015-04":                   "2015-04",
		"2015-04-08":                "2015-04-08",
		"2015-4-8":                  "2015-04-08",
		"2015/04/08":                "2015-04-08",
		"2021-03-02T10:00:00Z":      "2021-03-02",
		"2021-03-02T10:00:00+01:00": "2021-03-02",
		"2020-12-07 17:19:11":       "2020-12-07",
		"08.04.2015":                "2015-04-08",
		"8.4.2015":                  "2015-04-08",
		"04.2015":                   "2015-04",
		"4/2015":                    "2015-04",
		"September 2021":            "2021-09",
		"Sep. 2021":                 "2021-09",
		"April 8, 2015":             "2015-04-08",
		"8 April 2015":              "2015-04-08",
		"Juni 12, 2020":             "2020-06-12",
		"Oktober 3, 2019":           "2019-10-03",
		"Dezember 1, 2018":          "2018-12-01",
		"Mai 2017":                  "2017-05",
		"März 2017":                 "2017-03",
		// Day and month cannot be told apart: only the year is kept.
		"04/08/2015": "2015",
		// Impossible parts are dropped, not kept.
		"2015-02-30": "2015-02",
		"2015-13":    "2015",
		"c. 1999":    "1999",
		"undated":    "",
	}
	for in, want := range cases {
		if got := NormalizeDate(in); got != want {
			t.Errorf("NormalizeDate(%q) = %q, want %q", in, got, want)
		}
	}
	if got := NormalizeAccessDate("2021"); got != "" {
		t.Errorf("an access date without a day = %q, want empty", got)
	}
	if got := NormalizeAccessDate("2021-12-07 09:20:06"); got != "2021-12-07" {
		t.Errorf("NormalizeAccessDate = %q", got)
	}
}

func webDoc() db.Document {
	return db.Document{
		Description: "Baltimore Police used secret technology to track cellphones in thousands of cases",
		Authors:     "Justin Fenton",
		Creators:    []db.Creator{{Role: db.RoleAuthor, Given: "Justin", Family: "Fenton"}},
		Venue:       "baltimoresun.com",
		PubYear:     "2015",
		PubDate:     "2015-04-08",
		SourceURL:   "https://www.baltimoresun.com/maryland/bs-md-ci-stingray-case-20150408-story.html",
		AccessDate:  "2022-02-07",
		ItemType:    "webpage",
		CitationKey: "fenton2015baltimore",
	}
}

func TestWebPageCSL(t *testing.T) {
	item := FromDocument(webDoc()).CSL()
	if item.Type != "webpage" {
		t.Errorf("type = %q, want webpage", item.Type)
	}
	if item.ContainerTitle != "baltimoresun.com" {
		t.Errorf("container-title = %q, want the site", item.ContainerTitle)
	}
	if item.URL != webDoc().SourceURL {
		t.Errorf("URL = %q", item.URL)
	}
	if item.Accessed == nil || len(item.Accessed.DateParts) != 1 || len(item.Accessed.DateParts[0]) != 3 || item.Accessed.DateParts[0][2] != 7 {
		t.Errorf("accessed = %+v, want 2022-02-07", item.Accessed)
	}
	if item.Issued == nil || len(item.Issued.DateParts[0]) != 3 || item.Issued.DateParts[0][1] != 4 || item.Issued.DateParts[0][2] != 8 {
		t.Errorf("issued = %+v, want 2015-04-08", item.Issued)
	}
	b, _ := json.Marshal(item)
	if !strings.Contains(string(b), `"accessed":{"date-parts":[[2022,2,7]]}`) {
		t.Errorf("CSL-JSON lacks the accessed date: %s", b)
	}

	blog := webDoc()
	blog.ItemType = "blogPost"
	if got := FromDocument(blog).CSL().Type; got != "post-weblog" {
		t.Errorf("blog post type = %q", got)
	}
	forum := webDoc()
	forum.ItemType = "forumPost"
	if got := FromDocument(forum).CSL().Type; got != "post" {
		t.Errorf("forum post type = %q", got)
	}
}

// A web page stays one whatever an upstream lookup cached for its title, and
// is cited at its address rather than at a DOI.
func TestWebPageIgnoresCachedPaperRecord(t *testing.T) {
	d := webDoc()
	d.RawBibtex = "@article{x, title={Something}, journal={Some Journal}, year={2015}}"
	d.DOI = "10.1000/xyz"
	r := FromDocument(d)
	if !r.IsOnline() {
		t.Fatalf("type = %q, want online", r.Type)
	}
	if r.Venue != "baltimoresun.com" {
		t.Errorf("venue = %q, want the site", r.Venue)
	}
	if r.URL != d.SourceURL {
		t.Errorf("URL = %q, want the page's own", r.URL)
	}
}

func TestWebPageBibTeX(t *testing.T) {
	d := webDoc()
	d.SourceURL = "https://example.org/a_b/page%20one#part{1}"
	got := FromDocument(d).BibTeX()
	for _, want := range []string{
		"@misc{fenton2015baltimore,",
		"author       = {Fenton, Justin}",
		`howpublished = {\url{https://example.org/a_b/page\%20one\#part\%7B1\%7D}}`,
		"year         = {2015}",
		"month        = apr,",
		"note         = {baltimoresun.com. Accessed: 2022-02-07}",
		"urldate      = {2022-02-07}",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("BibTeX lacks %q:\n%s", want, got)
		}
	}
	for _, unwanted := range []string{"journal", "  url "} {
		if strings.Contains(got, unwanted) {
			t.Errorf("BibTeX has %q:\n%s", unwanted, got)
		}
	}
}

// A page credited to its own site does not name the site twice.
func TestWebPageBibTeXSiteIsAuthor(t *testing.T) {
	d := webDoc()
	d.Creators = []db.Creator{{Role: db.RoleAuthor, Literal: "GNSS-SDR"}}
	d.Venue = "GNSS-SDR"
	got := FromDocument(d).BibTeX()
	if !strings.Contains(got, "note         = {Accessed: 2022-02-07}") {
		t.Errorf("note should hold only the access date:\n%s", got)
	}
}

func TestWebPageRIS(t *testing.T) {
	got := FromDocument(webDoc()).RIS()
	for _, want := range []string{
		"TY  - ELEC\n", "AU  - Fenton, Justin\n", "T2  - baltimoresun.com\n",
		"PY  - 2015\n", "DA  - 2015/04/08/\n", "Y2  - 2022/02/07/\n",
		"UR  - " + webDoc().SourceURL + "\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("RIS lacks %q:\n%s", want, got)
		}
	}
	blog := webDoc()
	blog.ItemType = "blogPost"
	if got := FromDocument(blog).RIS(); !strings.HasPrefix(got, "TY  - BLOG\n") {
		t.Errorf("blog post RIS:\n%s", got)
	}
}

// A publication date only counts while it is the date of the year cited.
func TestPubDateYearMismatchIgnored(t *testing.T) {
	d := webDoc()
	d.PubYear = "2016"
	r := FromDocument(d)
	if r.Month != 0 || r.Day != 0 {
		t.Errorf("month/day = %d/%d from a date of another year", r.Month, r.Day)
	}
}

// Papers are untouched: no accessed date, the DOI as their address.
func TestPaperUnaffectedByWebFields(t *testing.T) {
	d := webDoc()
	d.ItemType = "journalArticle"
	d.DOI = "10.1000/xyz"
	d.VenueType = "journal"
	item := FromDocument(d).CSL()
	if item.Type != "article-journal" || item.Accessed != nil || item.URL != "https://doi.org/10.1000/xyz" {
		t.Errorf("paper CSL = type %q accessed %+v URL %q", item.Type, item.Accessed, item.URL)
	}
}

func TestBasisOfWebPage(t *testing.T) {
	if got := BasisOf(webDoc()); got != BasisWeb {
		t.Errorf("BasisOf = %q, want web", got)
	}
}
