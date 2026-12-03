package refimport

import "testing"

func TestParseCSLJSON(t *testing.T) {
	raw := `[
	 {"id":"lovelace1843","type":"article-journal","title":"Notes on the Analytical Engine",
	  "container-title":"Scientific Memoirs","volume":3,"page":"666-731","DOI":"10.1000/AE",
	  "author":[{"family":"Lovelace","given":"Ada"},{"literal":"Babbage Group"}],
	  "issued":{"date-parts":[[1843,"8"]]},"keyword":"history, computing",
	  "note":"Citation Key: lovelace1843notes"},
	 {"type":"article","title":"Attention","URL":"https://arxiv.org/abs/1706.03762","issued":{"raw":"June 2017"},
	  "citation-key":"vaswani2017"},
	 {"type":"book","title":""}
	]`
	got, err := ParseCSLJSON(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("want 2 entries (untitled dropped), got %d", len(got))
	}
	a := got[0]
	if a.Venue != "Scientific Memoirs" || a.Volume != "3" || a.Year != "1843" || a.DOI != "10.1000/ae" || a.VenueType != "journal" {
		t.Errorf("fields: %+v", a)
	}
	if len(a.Authors) != 2 || a.Authors[0] != "Ada Lovelace" || a.Authors[1] != "Babbage Group" {
		t.Errorf("authors: %#v", a.Authors)
	}
	if a.CitationKey != "lovelace1843notes" || len(a.Tags) != 2 {
		t.Errorf("key=%q tags=%#v", a.CitationKey, a.Tags)
	}
	b := got[1]
	if b.ArxivID != "1706.03762" || b.Year != "2017" || b.CitationKey != "vaswani2017" || b.VenueType != "preprint" {
		t.Errorf("preprint: %+v", b)
	}
	if _, err := ParseCSLJSON(`{"not": "csl"`); err == nil {
		t.Error("broken JSON should error")
	}
}
