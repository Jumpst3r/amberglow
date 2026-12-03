package bibgen

import (
	"testing"

	"github.com/Jumpst3r/amberglow/backend/db"
)

func TestItemTypeFromRecords(t *testing.T) {
	cases := []struct {
		name string
		d    db.Document
		want string
	}{
		{"bibtex report", db.Document{RawBibtex: "@techreport{k, title={T}}"}, "report"},
		{"bibtex misc then CSL", db.Document{RawBibtex: "@misc{k, title={T}}", RawCSL: `{"type":"book"}`}, "book"},
		{"venue type", db.Document{VenueType: "conference"}, "conferencePaper"},
		{"nothing", db.Document{}, ""},
		{"CoRR preprint", db.Document{RawBibtex: "@article{k, title={T}, journal={CoRR}}", RawCSL: `{"type":"article","genre":"preprint"}`}, "preprint"},
	}
	for _, c := range cases {
		if got := ItemTypeFromRecords(c.d); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}
