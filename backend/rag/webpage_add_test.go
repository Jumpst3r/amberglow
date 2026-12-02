package rag

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Jumpst3r/amberglow/backend/db"
)

func TestTitleFromURL(t *testing.T) {
	cases := map[string]string{
		"https://wiki.erni.io/books/lte-jamming/page/jamming-ideas": "Jamming ideas",
		"https://gnss-sdr.org/":                                  "gnss-sdr.org",
		"https://www.example.com":                                "example.com",
		"https://example.com/blog/my_first_post.html":            "My first post",
		"https://example.com/docs/index.html":                    "Docs",
		"https://example.com/item/12345":                         "example.com",
		"https://example.com/a/9f8e7d6c5b4a39281706f5e4d3c2b1a0": "example.com",
		"https://de.wikipedia.org/wiki/M%C3%BCnchen":             "München",
	}
	for in, want := range cases {
		if got := TitleFromURL(in); got != want {
			t.Errorf("TitleFromURL(%q) = %q, want %q", in, got, want)
		}
	}
}

// A page added by its address is a web page, read today, cited by that
// address; adding the same address again finds the first.
func TestAddWebPage(t *testing.T) {
	requireCrossrefTestDB(t)
	const user = "add-web-page-user"
	t.Cleanup(func() { _, _ = db.DB.Exec(`DELETE FROM documents WHERE user_id = $1`, user) })
	const addr = "https://wiki.example.org/books/lte/page/jamming-ideas"

	id, err := AddWebPage(context.Background(), user, "Test", addr, "", "")
	if err != nil {
		t.Fatal(err)
	}
	d, err := db.GetDocument(id)
	if err != nil {
		t.Fatal(err)
	}
	if !d.IsWebPage() || d.IsResearchPaper || d.SourceURL != addr || d.Description != "Jamming ideas" {
		t.Errorf("row: type=%q research=%v url=%q title=%q", d.ItemType, d.IsResearchPaper, d.SourceURL, d.Description)
	}
	if d.AccessDate != time.Now().UTC().Format("2006-01-02") {
		t.Errorf("access date = %q, want today", d.AccessDate)
	}
	if d.HasPDF == nil || *d.HasPDF {
		t.Errorf("has_pdf = %v, want false", d.HasPDF)
	}

	if err := db.UpdateDocumentFields(id, map[string]string{"pub_date": "2015-04-08", "pub_year": "2015"}); err != nil {
		t.Fatal(err)
	}
	docs, _, err := db.ListDocumentsWithVersion(user)
	if err != nil || len(docs) != 1 {
		t.Fatalf("list: %v, %d docs", err, len(docs))
	}
	if docs[0].PubDate != "2015-04-08" || docs[0].AccessDate == "" || docs[0].ItemType != "webpage" {
		t.Errorf("list row: pub_date=%q access=%q type=%q", docs[0].PubDate, docs[0].AccessDate, docs[0].ItemType)
	}
	cites, err := db.ListDocumentsForCitationByUser(user)
	if err != nil || len(cites) != 1 || cites[0].PubDate != "2015-04-08" || !cites[0].IsWebPage() {
		t.Fatalf("citation rows: %v %+v", err, cites)
	}

	_, err = AddWebPage(context.Background(), user, "Test", addr, "Again", "")
	var dup *DuplicateWebPageError
	if !errors.As(err, &dup) || dup.DocumentID != id {
		t.Errorf("second add: %v, want a duplicate of %s", err, id)
	}
}
