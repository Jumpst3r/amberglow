package bibgen

import (
	"strings"
	"testing"

	"github.com/Jumpst3r/amberglow/backend/db"
)

// What crossref.WorkCSL stores for a journal article.
const crossrefArticle = `{"type":"article-journal","title":"Deep learning","container-title":"Nature",
 "container-title-short":"Nature","author":[{"family":"LeCun","given":"Yann"},{"family":"King","given":"Martin Luther","suffix":"Jr."}],
 "issued":{"date-parts":[[2015,5,27]]},"volume":"521","issue":"7553","page":"436-444",
 "publisher":"Springer Science and Business Media LLC","ISSN":"0028-0836","DOI":"10.1038/nature14539","URL":"https://doi.org/10.1038/nature14539"}`

func TestFromDocument_CSLFillsWhatTheRowLacks(t *testing.T) {
	r := FromDocument(db.Document{
		Description: "Deep Learning (edited title)",
		DOI:         "10.1038/nature14539",
		RawCSL:      crossrefArticle,
	})
	if r.Title != "Deep Learning (edited title)" {
		t.Errorf("Title = %q, want the row's", r.Title)
	}
	if r.Type != "article" || r.Venue != "Nature" || r.Year != "2015" || r.Month != 5 {
		t.Errorf("type/venue/year/month = %q %q %q %d", r.Type, r.Venue, r.Year, r.Month)
	}
	if r.Volume != "521" || r.Number != "7553" || r.Pages != "436--444" || r.ISSN != "0028-0836" {
		t.Errorf("volume/number/pages/issn = %q %q %q %q", r.Volume, r.Number, r.Pages, r.ISSN)
	}
	if len(r.Authors) != 2 || r.Authors[1].Last != "King" || r.Authors[1].Suffix != "Jr." {
		t.Errorf("Authors = %+v, want the record's names", r.Authors)
	}
	if item := r.CSL(); item.ContainerShort != "Nature" {
		t.Errorf("container-title-short = %q", item.ContainerShort)
	}
}

func TestFromDocument_RowAndBibtexOutrankCSL(t *testing.T) {
	r := FromDocument(db.Document{
		Description: "Deep learning",
		Authors:     "Ann Lee",
		PubYear:     "2016",
		Venue:       "Nature (row)",
		Creators:    []db.Creator{author("Ann", "Lee")},
		RawBibtex:   "@article{lecun2015deep, journal = {Nature (dblp)}, volume = {999}, year = {2016}}",
		RawCSL:      crossrefArticle,
	})
	if r.Venue != "Nature" || r.Volume != "999" || r.Year != "2016" {
		t.Errorf("venue/volume/year = %q %q %q, want the DOI record's venue and the row's rest", r.Venue, r.Volume, r.Year)
	}
	if r.Month != 0 {
		t.Errorf("Month = %d, want none: the record's month belongs to 2015, not the row's 2016", r.Month)
	}
	if len(r.Authors) != 1 || r.Authors[0].Last != "Lee" {
		t.Errorf("Authors = %+v, want the stored creators", r.Authors)
	}
	if r.Key != "lecun2015deep" {
		t.Errorf("Key = %q, want the cached entry's", r.Key)
	}
}

func TestFromDocument_StoredKeyWins(t *testing.T) {
	r := FromDocument(db.Document{
		Description: "Deep learning", Authors: "Yann LeCun", PubYear: "2015",
		CitationKey: "lecun-nature",
		RawBibtex:   "@article{LeCun2015, year = {2015}}",
	})
	if r.Key != "lecun-nature" {
		t.Errorf("Key = %q, want the stored key", r.Key)
	}
}

func TestFromDocument_CrossrefPreprint(t *testing.T) {
	r := FromDocument(db.Document{
		Description: "A SARS-CoV-2 protein interaction map",
		DOI:         "10.1101/2020.03.22.002386",
		Publisher:   "Cold Spring Harbor Laboratory",
		RawCSL: `{"type":"article","genre":"Preprint","title":"x","publisher":"bioRxiv",
			"author":[{"family":"Gordon","given":"David E."}],"issued":{"date-parts":[[2020,3,22]]}}`,
	})
	item := r.CSL()
	if item.Type != "article" || item.Genre != "Preprint" || item.Publisher != "bioRxiv" {
		t.Errorf("CSL = type %q genre %q publisher %q", item.Type, item.Genre, item.Publisher)
	}
	if r.Type != "misc" {
		t.Errorf("BibTeX type = %q, want misc for a preprint", r.Type)
	}
}

func TestParseCSL_IsForgiving(t *testing.T) {
	for _, raw := range []string{"", "{}", "not json", "[1,2]", `{"title": {"nested": true}}`} {
		if rec := parseCSL(raw); rec.Title != "" || rec.Type != "" {
			t.Errorf("parseCSL(%q) = %+v, want empty", raw, rec)
		}
	}
	rec := parseCSL(`{"title":["First","Second"],"volume":12,"issued":{"date-parts":[["2019","13"]]},
		"author":[{"family":"Maaten","non-dropping-particle":"van der","given":"Laurens"}]}`)
	if rec.Title != "First" || rec.Volume != "12" {
		t.Errorf("title/volume = %q %q", rec.Title, rec.Volume)
	}
	if y, m := rec.date(); y != "2019" || m != 0 {
		t.Errorf("date = %q %d, want the year and no out-of-range month", y, m)
	}
	names := rec.names(rec.Author, db.RoleAuthor)
	if len(names) != 1 || names[0].Last != "van der Maaten" || !strings.HasPrefix(names[0].First, "Laurens") {
		t.Errorf("names = %+v", names)
	}
}

// DBLP's booktitle for an AAAI paper lists the co-located events, the place
// and the dates; the DOI's record names the proceedings once.
func TestFromDocument_DOIRecordVenueOverDBLPBooktitle(t *testing.T) {
	const booktitle = "Thirty-Sixth AAAI Conference on Artificial Intelligence, AAAI 2022, Thirty-Fourth Conference on Innovative Applications of Artificial Intelligence, IAAI 2022, The Twelveth Symposium on Educational Advances in Artificial Intelligence, EAAI 2022 Virtual Event, February 22 - March 1, 2022"
	d := db.Document{
		Description: "Edge-Aware Guidance Fusion Network for RGB-Thermal Scene Parsing",
		Venue:       booktitle,
		VenueType:   "conference",
		DOI:         "10.1609/aaai.v36i3.20269",
		RawBibtex:   "@inproceedings{DBLP:conf/aaai/ZhouDXQ22, booktitle = {" + booktitle + "}, year = {2022}}",
		RawCSL: `{"type":"article-journal","title":"Edge-Aware Guidance Fusion Network for RGB–Thermal Scene Parsing",
			"container-title":"Proceedings of the AAAI Conference on Artificial Intelligence","volume":"36","issue":"3",
			"page":"3571-3579","DOI":"10.1609/aaai.v36i3.20269"}`,
	}
	if r := FromDocument(d); r.Venue != "Proceedings of the AAAI Conference on Artificial Intelligence" {
		t.Errorf("Venue = %q, want the DOI record's", r.Venue)
	}

	// The owner's venue stays.
	d.Venue = "AAAI 2022"
	d.FieldSources = map[string]string{"venue": db.FieldSourceUser}
	if r := FromDocument(d); r.Venue != "AAAI 2022" {
		t.Errorf("Venue = %q, want the owner's", r.Venue)
	}

	// A record of another DOI (the row's DOI was changed since) says nothing.
	d.FieldSources = nil
	d.Venue = booktitle
	d.DOI = "10.1000/other"
	if r := FromDocument(d); r.Venue != booktitle {
		t.Errorf("Venue = %q, want the row's: the cached record is another DOI's", r.Venue)
	}
}
