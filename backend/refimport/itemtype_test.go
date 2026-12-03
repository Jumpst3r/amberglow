package refimport

import "testing"

func TestParsersKeepTheItemType(t *testing.T) {
	bib := ParseBibtex(`@techreport{smith21,
  title = {Measuring Things},
  author = {Smith, Jane},
  institution = {Acme Labs},
  number = {TR-2021-04},
  year = {2021}
}
@online{page,
  title = {A Page},
  url = {https://example.org/a},
  urldate = {2024-03-05}
}
@misc{x, title = {Something}}`)
	if len(bib) != 3 {
		t.Fatalf("parsed %d entries", len(bib))
	}
	if bib[0].ItemType != "report" || bib[0].Publisher != "Acme Labs" || bib[0].Number != "TR-2021-04" {
		t.Errorf("techreport: %+v", bib[0])
	}
	if bib[1].ItemType != "webpage" || bib[1].AccessDate != "2024-03-05" {
		t.Errorf("online: %+v", bib[1])
	}
	if bib[2].ItemType != "" {
		t.Errorf("misc typed as %q", bib[2].ItemType)
	}

	ris := ParseRIS("TY  - STAND\nTI  - HTTP Semantics\nPY  - 2022\nER  - \n")
	if len(ris) != 1 || ris[0].ItemType != "standard" {
		t.Errorf("RIS standard: %+v", ris)
	}
}

func TestTypedEntriesSayWhetherTheyArePapers(t *testing.T) {
	cases := []struct {
		e    RefEntry
		want bool
	}{
		{RefEntry{ItemType: "book", Venue: "x", DOI: "10.1/x"}, false},
		{RefEntry{ItemType: "conferencePaper"}, true},
		{RefEntry{ItemType: "report", VenueType: "report"}, true},
		{RefEntry{ItemType: "webpage", Venue: "Site"}, false},
		{RefEntry{Venue: "Nature"}, true},
	}
	for _, c := range cases {
		if got := looksLikeResearchPaper(c.e); got != c.want {
			t.Errorf("%+v: %v, want %v", c.e, got, c.want)
		}
	}
}

// The app's own RIS and CSL exports carry the day a page was read back in.
func TestParsersKeepTheAccessDate(t *testing.T) {
	ris := ParseRIS("TY  - ELEC\nTI  - A page\nUR  - https://example.org/\nY2  - 2026/11/30/\nER  - \n")
	if len(ris) != 1 || ris[0].AccessDate != "2026/11/30" {
		t.Fatalf("RIS = %+v", ris)
	}
	csl, err := ParseCSLJSON(`[{"type":"webpage","title":"A page","URL":"https://example.org/","accessed":{"date-parts":[[2026,11,30]]}}]`)
	if err != nil || len(csl) != 1 || csl[0].AccessDate != "2026-11-30" {
		t.Fatalf("CSL = %+v, %v", csl, err)
	}
}
