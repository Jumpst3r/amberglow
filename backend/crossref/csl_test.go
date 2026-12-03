package crossref

import (
	"encoding/json"
	"testing"
)

func workFrom(t *testing.T, src string) fullWork {
	t.Helper()
	var w fullWork
	if err := json.Unmarshal([]byte(src), &w); err != nil {
		t.Fatalf("fixture: %v", err)
	}
	return w
}

// A journal article as /works/{doi} returns it (trimmed to the fields read).
func TestToCSL_JournalArticle(t *testing.T) {
	w := workFrom(t, `{
		"DOI": "10.1038/nature14539", "type": "journal-article",
		"title": ["Deep learning"], "subtitle": [],
		"container-title": ["Nature"], "short-container-title": ["Nature"],
		"author": [
			{"given": "Yann", "family": "LeCun", "sequence": "first", "affiliation": []},
			{"given": "Martin Luther", "family": "King", "suffix": "Jr."},
			{"name": "The Deep Learning Consortium"}
		],
		"issued": {"date-parts": [[2015, 5, 27]]},
		"volume": "521", "issue": "7553", "page": "436-444",
		"publisher": "Springer Science and Business Media LLC",
		"ISSN": ["0028-0836", "1476-4687"]
	}`)
	item := w.toCSL()
	if item.Type != "article-journal" || item.Title != "Deep learning" || item.ContainerTitle != "Nature" {
		t.Errorf("item = %+v", item)
	}
	if len(item.Author) != 3 || item.Author[1].Suffix != "Jr." || item.Author[2].Literal != "The Deep Learning Consortium" {
		t.Errorf("authors = %+v", item.Author)
	}
	if got := item.Issued.DateParts[0]; len(got) != 3 || got[0] != 2015 || got[1] != 5 {
		t.Errorf("issued = %v", got)
	}
	if item.ISSN != "0028-0836" || item.URL != "https://doi.org/10.1038/nature14539" || item.Year() != "2015" {
		t.Errorf("ISSN = %q, URL = %q, year = %q", item.ISSN, item.URL, item.Year())
	}
}

func TestToCSL_PreprintChapterAndFallbacks(t *testing.T) {
	pre := workFrom(t, `{
		"DOI": "10.1101/2020.03.22.002386", "type": "posted-content", "subtype": "preprint",
		"title": ["A SARS-CoV-2-Human Protein-Protein Interaction Map"],
		"author": [{"given": "David E.", "family": "Gordon"}],
		"institution": [{"name": "bioRxiv"}],
		"publisher": "Cold Spring Harbor Laboratory",
		"posted": {"date-parts": [[2020, 3, 22]]},
		"published-online": {"date-parts": [[2020, 3, 23]]}
	}`).toCSL()
	if pre.Type != "article" || pre.Genre != "Preprint" || pre.Publisher != "bioRxiv" {
		t.Errorf("preprint = %+v", pre)
	}
	if pre.Year() != "2020" {
		t.Errorf("preprint year = %q, want the published-online fallback", pre.Year())
	}

	ch := workFrom(t, `{
		"DOI": "10.1007/978-3-030-58452-8_13", "type": "book-chapter",
		"title": ["End-to-End Object Detection with Transformers"], "subtitle": ["DETR"],
		"container-title": ["Lecture Notes in Computer Science", "Computer Vision – ECCV 2020"],
		"issued": {"date-parts": [[2020]]}, "page": "213-229",
		"ISBN": ["9783030584511", "9783030584528"], "publisher-location": "Cham",
		"article-number": "13"
	}`).toCSL()
	if ch.Type != "chapter" || ch.Title != "End-to-End Object Detection with Transformers: DETR" {
		t.Errorf("chapter = %+v", ch)
	}
	if ch.ISBN != "9783030584511" || ch.PublisherPlace != "Cham" || ch.Page != "213-229" {
		t.Errorf("chapter fields = %+v", ch)
	}

	artNo := workFrom(t, `{"type": "journal-article", "title": ["X"], "article-number": "e1234", "issued": {"date-parts": [[null]]}}`).toCSL()
	if artNo.Page != "e1234" || artNo.Issued != nil {
		t.Errorf("article-number page = %q, issued = %+v", artNo.Page, artNo.Issued)
	}
	if untitled := workFrom(t, `{"type": "journal-article", "title": []}`).toCSL(); untitled != nil {
		t.Errorf("an untitled record should yield nothing, got %+v", untitled)
	}
	if odd := workFrom(t, `{"type": "component", "title": ["Figure 3"]}`).toCSL(); odd.Type != "document" {
		t.Errorf("unknown type = %q, want document", odd.Type)
	}
}

func TestCSLItemsFromWorks(t *testing.T) {
	body := []byte(`{"message":{"items":[
		{"DOI":"10.7551/mitpress/1.001.0001","type":"monograph","title":["Probabilistic Methods for Robot Perception"],
		 "author":[{"given":"Ingrid","family":"Halvorsen"}],"publisher":"Northfield University Press","publisher-location":"Cambridge, MA",
		 "ISBN":["9780262035613"],"edition-number":"2","issued":{"date-parts":[[2019,3]]}},
		{"DOI":"10.7551/x","type":"book-chapter","title":[]}
	]}}`)
	items, err := cslItemsFromWorks(body)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 {
		t.Fatalf("got %d items, want the one with a title", len(items))
	}
	var item CSLItem
	if err := json.Unmarshal(items[0], &item); err != nil {
		t.Fatal(err)
	}
	if item.Type != "book" || item.PublisherPlace != "Cambridge, MA" || item.Edition != "2" || item.ISBN != "9780262035613" {
		t.Errorf("got %+v", item)
	}
}
