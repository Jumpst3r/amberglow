package rag

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/Jumpst3r/amberglow/backend/crossref"
	"github.com/Jumpst3r/amberglow/backend/db"
)

func TestRFCDOI(t *testing.T) {
	for in, want := range map[string]string{"RFC 9110": "10.17487/RFC9110", "rfc791": "10.17487/RFC0791", "RFC 0793": "10.17487/RFC0793", "ISO 9001": "", "RFC": ""} {
		if got := rfcDOI(in); got != want {
			t.Errorf("rfcDOI(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestWorkRecordFields(t *testing.T) {
	item := crossref.CSLItem{Title: "A Book", Publisher: "Press", PublisherPlace: "Cambridge", Edition: "2", ISBN: "978-0-262-03561-3",
		ContainerTitle: "Series?", Volume: "3", DOI: "10.1/X",
		Issued: &struct {
			DateParts [][]int `json:"date-parts"`
		}{DateParts: [][]int{{2019, 3}}}}
	got := workRecordFields(item, "book")
	want := map[string]string{"description": "A Book", "doi": "10.1/x", "pub_date": "2019-03", "publisher": "Press",
		"publisher-place": "Cambridge", "edition": "2", "ISBN": "9780262035613"}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
	}
	if _, ok := got["venue"]; ok {
		t.Errorf("a book got a venue: %v", got)
	}
	if _, ok := got["volume"]; ok {
		t.Errorf("a book got a volume: %v", got)
	}
}

func TestWorkTitlesAgree(t *testing.T) {
	if !workTitlesAgree("HTTP Semantics", "HTTP semantics") || !workTitlesAgree("Probabilistic Methods for Robot Perception: Second Edition", "Probabilistic Methods for Robot Perception") {
		t.Error("the same title did not agree")
	}
	if workTitlesAgree("HTTP Semantics", "HTTP/1.1 Message Syntax and Routing") || workTitlesAgree("", "x") {
		t.Error("different titles agreed")
	}
}

func fakeISBNLookup(t *testing.T, items ...string) *[]string {
	t.Helper()
	var asked []string
	prev := crossrefISBNLookup
	crossrefISBNLookup = func(_ context.Context, isbn string) ([]json.RawMessage, error) {
		asked = append(asked, isbn)
		var out []json.RawMessage
		for _, it := range items {
			out = append(out, json.RawMessage(it))
		}
		return out, nil
	}
	t.Cleanup(func() { crossrefISBNLookup = prev })
	return &asked
}

const workIDOwner = "work-identifiers@example.com"

func seedWork(t *testing.T, id, sql string, args ...any) {
	t.Helper()
	if _, err := db.DB.Exec(sql, append([]any{id, workIDOwner}, args...)...); err != nil {
		t.Fatalf("seed: %v", err)
	}
	t.Cleanup(func() { db.DB.Exec(`DELETE FROM documents WHERE user_id = $1`, workIDOwner) })
}

// An RFC is looked up by the DOI its number implies. The record replaces what
// was read off the pages, confirms what it agrees with, and leaves the
// owner's own facts alone.
func TestEnrichWorkFromIdentifiersRFC(t *testing.T) {
	requireCrossrefTestDB(t)
	const id = "acacacac-0000-0000-0000-000000000001"
	seedWork(t, id, `INSERT INTO documents (id, file_name, description, authors, user_id, user_name, item_type, number, publisher, pub_date, pub_year, version, field_sources)
		VALUES ($1, 'rfc.pdf', 'HTTP Semantics', 'R Fielding', $2, 'T', 'standard', 'RFC 9110', 'IETF', '2022-06', '2022', 'Draft',
		        '{"publisher": "pdf", "pub_date": "pdf", "authors": "pdf", "version": "user"}')`)
	asked := fakeCrossref(t, `{"type":"report","title":"HTTP Semantics","publisher":"RFC Editor","DOI":"10.17487/RFC9110",
		"author":[{"family":"Fielding","given":"R."},{"family":"Nottingham","given":"M."}],"issued":{"date-parts":[[2022,6]]}}`, nil)

	if !EnrichWorkFromIdentifiers(context.Background(), "test", id, "") {
		t.Fatal("no record applied")
	}
	if len(*asked) != 1 || (*asked)[0] != "10.17487/rfc9110" {
		t.Errorf("asked %v", *asked)
	}
	d, err := db.GetDocument(id)
	if err != nil {
		t.Fatal(err)
	}
	if d.Publisher != "RFC Editor" || d.FieldSources["publisher"] != db.FieldSourceCrossref {
		t.Errorf("publisher %q source %q", d.Publisher, d.FieldSources["publisher"])
	}
	if d.PubDate != "2022-06" || d.FieldSources["pub_date"] != db.FieldSourceCrossref {
		t.Errorf("an agreeing date was not confirmed: %q %q", d.PubDate, d.FieldSources["pub_date"])
	}
	if d.DOI != "10.17487/rfc9110" && d.DOI != "10.17487/RFC9110" {
		t.Errorf("doi %q", d.DOI)
	}
	if d.Authors == "R Fielding" || d.FieldSources["authors"] != db.FieldSourceCrossref {
		t.Errorf("authors read off the pages were not replaced: %q %v", d.Authors, d.FieldSources)
	}
	if d.ItemType != "standard" || d.Version != "Draft" || d.FieldSources["version"] != db.FieldSourceUser {
		t.Errorf("type or owner's version changed: %q %q", d.ItemType, d.Version)
	}
	if d.RawCSL == "" {
		t.Error("the record was not cached")
	}
}

// A DOI on the pages that is another work's (a cited paper) is not used.
func TestEnrichWorkFromIdentifiersRejectsOtherWork(t *testing.T) {
	requireCrossrefTestDB(t)
	const id = "acacacac-0000-0000-0000-000000000002"
	seedWork(t, id, `INSERT INTO documents (id, file_name, description, user_id, user_name, item_type, publisher, field_sources)
		VALUES ($1, 'wp.pdf', 'Zero-Trust Networking for Industrial Control Systems', $2, 'T', 'report', 'Halvorsen', '{"publisher": "pdf"}')`)
	fakeCrossref(t, `{"type":"article-journal","title":"A Survey of SCADA Security","publisher":"Elsevier","DOI":"10.1016/j.x.2020.1"}`, nil)

	if EnrichWorkFromIdentifiers(context.Background(), "test", id, "See also https://doi.org/10.1016/j.x.2020.1 for a survey.") {
		t.Fatal("another work's record was applied")
	}
	d, _ := db.GetDocument(id)
	if d.Publisher != "Halvorsen" || d.RawCSL != "" {
		t.Errorf("the row changed: %q %q", d.Publisher, d.RawCSL)
	}
}

// A book is looked up by its ISBN; of the records under it, the whole book's
// is taken, and fills what is empty.
func TestEnrichWorkFromIdentifiersISBN(t *testing.T) {
	requireCrossrefTestDB(t)
	const id = "acacacac-0000-0000-0000-000000000003"
	seedWork(t, id, `INSERT INTO documents (id, file_name, description, user_id, user_name, item_type, publisher, csl_fields, field_sources)
		VALUES ($1, 'b.pdf', 'Probabilistic Methods for Robot Perception', $2, 'T', 'book', 'Owner Press', '{"ISBN": "978-0-262-03561-3"}', '{"publisher": "user"}')`)
	fakeCrossref(t, "", nil)
	asked := fakeISBNLookup(t,
		`{"type":"chapter","title":"Chapter 1: Sensors","ISBN":"9780262035613"}`,
		`{"type":"book","title":"Probabilistic Methods for Robot Perception","publisher":"Northfield University Press","publisher-place":"Cambridge, MA","edition":"2","ISBN":"9780262035613","DOI":"10.7551/np/1","issued":{"date-parts":[[2019]]}}`)

	if !EnrichWorkFromIdentifiers(context.Background(), "test", id, "") {
		t.Fatal("no record applied")
	}
	if len(*asked) != 1 || (*asked)[0] != "9780262035613" {
		t.Errorf("asked %v", *asked)
	}
	d, _ := db.GetDocument(id)
	if d.Publisher != "Owner Press" {
		t.Errorf("the owner's publisher was replaced: %q", d.Publisher)
	}
	if d.WorkFields["publisher-place"] != "Cambridge, MA" || d.WorkFields["edition"] != "2" || d.PubYear != "2019" {
		t.Errorf("empty facts not filled: %v year %q", d.WorkFields, d.PubYear)
	}
	if d.FieldSources["publisher-place"] != db.FieldSourceCrossref {
		t.Errorf("sources %v", d.FieldSources)
	}
}
