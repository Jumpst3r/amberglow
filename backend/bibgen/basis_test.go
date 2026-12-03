package bibgen

import (
	"testing"

	"github.com/Jumpst3r/amberglow/backend/db"
)

func TestBasisOf(t *testing.T) {
	cases := []struct {
		name string
		doc  db.Document
		want Basis
	}{
		{"DBLP match", db.Document{DblpRec: "conf/uss/X24", RawBibtex: "@inproceedings{x, title={T}}"}, BasisDblp},
		{"typed import", db.Document{RawBibtex: "@book{b, title={T}}"}, BasisImport},
		{"Crossref record", db.Document{DOI: "10.1/x", RawCSL: `{"type":"article-journal"}`}, BasisCrossref},
		{"@misc placeholder with Crossref", db.Document{RawBibtex: "@misc{m, title={T}}", DOI: "10.1/x", RawCSL: `{"type":"article-journal"}`}, BasisCrossref},
		{"DOI, Crossref has no record", db.Document{DOI: "10.48550/arxiv.1", RawCSL: "{}"}, BasisDOI},
		{"names typed by hand", db.Document{Creators: []db.Creator{{Source: db.CreatorSourceUser, Family: "Doe"}}}, BasisEdited},
		{"parsed names only", db.Document{Authors: "Jane Doe", Creators: []db.Creator{{Source: db.CreatorSourceParsed, Family: "Doe"}}}, BasisExtracted},
		{"@misc placeholder only", db.Document{RawBibtex: "@misc{m, title={T}}"}, BasisExtracted},
		{"DBLP key whose entry never rendered", db.Document{DblpRec: "conf/x/Y"}, BasisExtracted},
	}
	for _, tc := range cases {
		if got := BasisOf(tc.doc); got != tc.want {
			t.Errorf("%s: BasisOf = %q, want %q", tc.name, got, tc.want)
		}
	}
}
