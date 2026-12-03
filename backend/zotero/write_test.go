package zotero

import (
	"bytes"
	"reflect"
	"strings"
	"testing"
)

// The account export writes Zotero RDF so that this package's own parser
// (the Zotero import) can read it back. Everything the import keeps must
// survive the trip.
func TestWriteRDFRoundTripsThroughParse(t *testing.T) {
	items := []ExportItem{
		{
			Key:            "11111111-1111-4111-8111-111111111111",
			ItemType:       "journalArticle",
			Title:          `Attention & "everything" <you> need`,
			Creators:       []Person{{Given: "Ada", Family: "Lovelace"}, {Given: "Alan", Family: "Turing"}},
			Abstract:       "We show things.",
			Date:           "2021",
			Venue:          "Journal of Things",
			Volume:         "12",
			Number:         "3",
			Pages:          "1-10",
			Publisher:      "ACM",
			DOI:            "10.1145/abc.def",
			URL:            "https://example.org/paper?a=1&b=2",
			CitationKey:    "lovelace2021attention",
			Tags:           []string{"to-read", "ml"},
			Notes:          []string{"<p>My <b>note</b> &amp; more</p>", `<h1 data-amberglow="highlights">Highlights</h1><p>x</p>`},
			Attachment:     &ExportAttachment{Path: "files/1111/Lovelace - 2021 - Attention #1.pdf", Title: "Full Text PDF"},
			CollectionKeys: []string{"c-child"},
		},
		{
			Key:            "22222222-2222-4222-8222-222222222222",
			ItemType:       "conferencePaper",
			Title:          "A conference paper",
			Venue:          "NeurIPS",
			Date:           "2019",
			CollectionKeys: []string{"c-root", "c-other"},
		},
		{Key: "33333333-3333-4333-8333-333333333333", ItemType: "document", Title: "Loose"},
	}
	cols := []ExportCollection{
		{Key: "c-root", Name: "Thesis"},
		{Key: "c-child", Name: "Related/work", ParentKey: "c-root"},
		{Key: "c-other", Name: "Reading"},
	}

	var buf bytes.Buffer
	if err := WriteRDF(&buf, items, cols); err != nil {
		t.Fatal(err)
	}
	written := buf.String()
	got, err := Parse(strings.NewReader(written))
	if err != nil {
		t.Fatalf("parse: %v\n%s", err, written)
	}
	if len(got) != 3 {
		t.Fatalf("got %d items, want 3", len(got))
	}
	byID := map[string]Item{}
	for _, it := range got {
		byID[it.ID] = it
	}

	a := byID["#item_11111111-1111-4111-8111-111111111111"]
	checks := map[string][2]string{
		"title":        {a.Title, items[0].Title},
		"authors":      {a.Authors, "Ada Lovelace, Alan Turing"},
		"year":         {a.Year, "2021"},
		"abstract":     {a.Abstract, "We show things."},
		"venue":        {a.Venue, "Journal of Things"},
		"volume":       {a.Volume, "12"},
		"number":       {a.Number, "3"},
		"pages":        {a.Pages, "1-10"},
		"publisher":    {a.Publisher, "ACM"},
		"doi":          {a.DOI, "10.1145/abc.def"},
		"url":          {a.URL, "https://example.org/paper?a=1&b=2"},
		"citation key": {a.CitationKey, "lovelace2021attention"},
		"item type":    {a.ItemType, "journalArticle"},
	}
	for name, c := range checks {
		if c[0] != c[1] {
			t.Errorf("%s: got %q, want %q", name, c[0], c[1])
		}
	}
	if !reflect.DeepEqual(a.Creators, items[0].Creators) {
		t.Errorf("creators: %+v", a.Creators)
	}
	if !reflect.DeepEqual(a.Tags, []string{"to-read", "ml"}) {
		t.Errorf("tags: %v", a.Tags)
	}
	if !reflect.DeepEqual(a.Notes, items[0].Notes) {
		t.Errorf("notes: %q", a.Notes)
	}
	if !reflect.DeepEqual(a.AttachmentPaths, []string{"files/1111/Lovelace - 2021 - Attention #1.pdf"}) {
		t.Errorf("attachments: %q", a.AttachmentPaths)
	}
	// "/" inside a collection name is not a level separator.
	if !reflect.DeepEqual(a.Collections, []string{"Thesis/Related-work"}) {
		t.Errorf("collections: %v", a.Collections)
	}

	b := byID["#item_22222222-2222-4222-8222-222222222222"]
	if b.Venue != "NeurIPS" || b.ItemType != "conferencePaper" {
		t.Errorf("conference paper: venue %q type %q", b.Venue, b.ItemType)
	}
	if !reflect.DeepEqual(b.Collections, []string{"Reading", "Thesis"}) {
		t.Errorf("conference collections: %v", b.Collections)
	}
	if c := byID["#item_33333333-3333-4333-8333-333333333333"]; c.Title != "Loose" || len(c.Collections) != 0 {
		t.Errorf("loose item: %+v", c)
	}
	if !strings.Contains(written, "Attention%20%231.pdf") {
		t.Error("attachment path not percent-encoded")
	}
}
