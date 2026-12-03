package bibgen

import (
	"testing"

	"github.com/Jumpst3r/amberglow/backend/db"
)

func TestDiffCitations(t *testing.T) {
	doc := db.Document{
		Description: "Deep learning", Authors: "Yann Lecun", DOI: "10.1038/nature14539",
		Creators: []db.Creator{{Role: db.RoleAuthor, Given: "Yann", Family: "Lecun", Source: db.CreatorSourceParsed}},
		// The backfill fixes keys before it fetches records, so the year the
		// record supplies does not move the key.
		CitationKey: "lecundeep",
	}
	before := FromDocument(doc)

	if got := DiffCitations(before, before); len(got) != 0 {
		t.Errorf("identical citations differ: %+v", got)
	}

	doc.RawCSL = crossrefArticle
	doc.Creators = []db.Creator{author("Yann", "LeCun"), author("Martin Luther", "King, Jr.")}
	got := DiffCitations(before, FromDocument(doc))

	want := map[string][2]string{
		"author":          {"Lecun, Yann", "LeCun, Yann; King, Martin Luther, Jr."},
		"issued":          {"", "2015-05"},
		"container-title": {"", "Nature"},
		"type":            {"document", "article-journal"},
		"volume":          {"", "521"},
		"ISSN":            {"", "0028-0836"},
	}
	seen := map[string]bool{}
	for _, c := range got {
		seen[c.Field] = true
		if w, ok := want[c.Field]; ok && (c.Before != w[0] || c.After != w[1]) {
			t.Errorf("%s: %q → %q, want %q → %q", c.Field, c.Before, c.After, w[0], w[1])
		}
	}
	for f := range want {
		if !seen[f] {
			t.Errorf("no change reported for %s in %+v", f, got)
		}
	}
	if seen["title"] || seen["DOI"] || seen["citation-key"] {
		t.Errorf("unchanged fields reported: %+v", got)
	}
}
