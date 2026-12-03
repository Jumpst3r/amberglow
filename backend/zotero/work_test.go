package zotero

import (
	"bytes"
	"strings"
	"testing"
)

// A report, a book and a talk go out with what they are cited by and come
// back with it.
func TestWorkFieldsRoundTrip(t *testing.T) {
	items := []ExportItem{
		{Key: "r", ItemType: "report", Title: "Measuring Things", Publisher: "Acme Labs", Place: "Zurich", Number: "TR-2021-04", Genre: "Technical report", Date: "2021"},
		{Key: "b", ItemType: "book", Title: "A Book", Publisher: "MIT Press", Place: "Cambridge, MA", Edition: "2nd", ISBN: "978-0-262-00000-0", Date: "2019"},
		{Key: "p", ItemType: "presentation", Title: "Fast Things", Event: "FOSDEM", Date: "2023"},
	}
	var buf bytes.Buffer
	if err := WriteRDF(&buf, items, nil); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(buf.String(), "<bib:Journal>") {
		t.Errorf("a report's number or a talk's meeting was filed as a journal:\n%s", buf.String())
	}
	parsed, err := Parse(&buf)
	if err != nil {
		t.Fatal(err)
	}
	byTitle := map[string]Item{}
	for _, it := range parsed {
		byTitle[it.Title] = it
	}
	r := byTitle["Measuring Things"]
	if r.ItemType != "report" || r.Publisher != "Acme Labs" || r.Place != "Zurich" || r.Number != "TR-2021-04" || r.Genre != "Technical report" {
		t.Errorf("report: %+v", r)
	}
	b := byTitle["A Book"]
	if b.Edition != "2nd" || b.ISBN != "978-0-262-00000-0" || b.Place != "Cambridge, MA" || b.Publisher != "MIT Press" {
		t.Errorf("book: %+v", b)
	}
	if b.DOI != "" {
		t.Errorf("an ISBN was read as a DOI: %q", b.DOI)
	}
	p := byTitle["Fast Things"]
	if p.ItemType != "presentation" || p.Venue != "FOSDEM" {
		t.Errorf("presentation: %+v", p)
	}
	if wf := workFieldsOf(p); wf["event-title"] != "FOSDEM" {
		t.Errorf("presentation work fields: %v", wf)
	}
}
