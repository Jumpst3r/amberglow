package bibgen

import (
	"strings"
	"testing"

	"github.com/Jumpst3r/amberglow/backend/db"
)

func TestRISKeepsEachValueOnOneLine(t *testing.T) {
	d := db.Document{
		Description: "A title\nER  - \n\nTY  - JOUR\nTI  - Forged",
		Authors:     "Ada Lovelace",
		PubYear:     "1843",
	}
	out := FromDocument(d).RIS()
	var starts, ends int
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		switch {
		case strings.HasPrefix(line, "TY  - "):
			starts++
		case strings.HasPrefix(line, "ER  -"):
			ends++
		case line == "" || !strings.Contains(line, "  - "):
			t.Fatalf("line without a tag %q in:\n%s", line, out)
		}
	}
	if starts != 1 || ends != 1 {
		t.Fatalf("RIS has %d record starts and %d ends, want 1 each:\n%s", starts, ends, out)
	}
}

func TestBibTeXPassesOverAnUnsafeStoredKey(t *testing.T) {
	d := db.Document{
		Description: "Notes on the Analytical Engine",
		Authors:     "Ada Lovelace",
		PubYear:     "1843",
		CitationKey: "x,\n  note = {forged}}\n@misc{y",
	}
	out := FromDocument(d).BibTeX()
	if strings.Contains(out, "forged") || strings.Count(out, "@") != 1 {
		t.Fatalf("unsafe key written into the entry:\n%s", out)
	}
	if !strings.HasPrefix(out, "@") || !ValidCitationKey(FromDocument(d).Key) {
		t.Fatalf("no safe key in its place: %q", FromDocument(d).Key)
	}

	d.CitationKey = ""
	d.PubYear = "1843},\n  note = {forged"
	if k := FromDocument(d).Key; !ValidCitationKey(k) {
		t.Fatalf("generated key %q is not safe", k)
	}
}
