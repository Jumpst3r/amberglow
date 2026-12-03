package bibgen

import (
	"strings"
	"testing"

	"github.com/Jumpst3r/amberglow/backend/db"
)

func contains(t *testing.T, what, out string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(out, w) {
			t.Errorf("%s missing %q:\n%s", what, w, out)
		}
	}
}

func absent(t *testing.T, what, out string, nots ...string) {
	t.Helper()
	for _, n := range nots {
		if strings.Contains(out, n) {
			t.Errorf("%s has %q:\n%s", what, n, out)
		}
	}
}

// A report uploaded as a PDF: the issuing institution, its number and type.
func TestWork_Report(t *testing.T) {
	r := FromDocument(db.Document{
		ItemType: "report", Description: "Measuring Things", Authors: "Jane Smith", PubYear: "2021",
		Publisher: "Acme Labs", Number: "TR-2021-04", Version: "Rev B",
		WorkFields: map[string]string{"genre": "Technical report", "publisher-place": "Zurich"},
	})
	contains(t, "BibTeX", r.BibTeX(), "@techreport{", "institution = {Acme Labs}", "number    = {TR-2021-04}", "type      = {Technical report}", "address   = {Zurich}", "version   = {Rev B}")
	absent(t, "BibTeX", r.BibTeX(), "publisher =")
	contains(t, "RIS", r.RIS(), "TY  - RPRT", "PB  - Acme Labs", "IS  - TR-2021-04", "M3  - Technical report", "CY  - Zurich")
	m := cslJSON(t, r)
	if m["type"] != "report" || m["number"] != "TR-2021-04" || m["publisher"] != "Acme Labs" || m["genre"] != "Technical report" || m["version"] != "Rev B" {
		t.Errorf("CSL = %v", m)
	}
	if _, ok := m["issue"]; ok {
		t.Error("CSL report has an issue")
	}
}

// A standard: classic BibTeX has no entry type for one, so it is a report
// whose type says "Standard"; CSL and RIS have their own.
func TestWork_Standard(t *testing.T) {
	r := FromDocument(db.Document{
		ItemType: "standard", Description: "HTTP Semantics", PubYear: "2022", PubDate: "2022-06",
		Publisher: "IETF", Number: "RFC 9110",
		Creators: []db.Creator{{Literal: "Internet Engineering Task Force", Role: db.RoleAuthor}},
	})
	contains(t, "BibTeX", r.BibTeX(), "@techreport{", "type      = {Standard}", "institution = {IETF}", "number    = {RFC 9110}", "month     = jun,")
	contains(t, "RIS", r.RIS(), "TY  - STAND", "DA  - 2022/06//")
	m := cslJSON(t, r)
	if m["type"] != "standard" || m["number"] != "RFC 9110" || m["publisher"] != "IETF" {
		t.Errorf("CSL = %v", m)
	}
}

// A talk names the meeting it was given at, never as a container.
func TestWork_Presentation(t *testing.T) {
	r := FromDocument(db.Document{
		ItemType: "presentation", Description: "Fast Things", Authors: "Ann Lee", PubYear: "2023",
		WorkFields: map[string]string{"event-title": "FOSDEM", "event-place": "Brussels"},
	})
	contains(t, "BibTeX", r.BibTeX(), "@misc{", "howpublished = {FOSDEM, Brussels}")
	contains(t, "RIS", r.RIS(), "TY  - SLIDE", "T2  - FOSDEM, Brussels")
	m := cslJSON(t, r)
	if m["type"] != "speech" || m["event-title"] != "FOSDEM" || m["event"] != "FOSDEM" || m["event-place"] != "Brussels" {
		t.Errorf("CSL = %v", m)
	}
	if _, ok := m["container-title"]; ok {
		t.Error("CSL speech has a container")
	}
}

// What the owner typed wins over a cached upstream record.
func TestWork_BookFieldsFromOwner(t *testing.T) {
	r := FromDocument(db.Document{
		ItemType: "book", Description: "A Book", Authors: "Ann Lee", PubYear: "2019", Publisher: "MIT Press",
		RawBibtex:  "@book{lee2019, isbn = {111}, edition = {1st}}",
		WorkFields: map[string]string{"ISBN": "978-0-262-00000-0", "edition": "2nd", "publisher-place": "Cambridge, MA"},
	})
	contains(t, "BibTeX", r.BibTeX(), "@book{", "isbn      = {978-0-262-00000-0}", "edition   = {2nd}", "address   = {Cambridge, MA}", "publisher = {MIT Press}")
	m := cslJSON(t, r)
	if m["type"] != "book" || m["ISBN"] != "978-0-262-00000-0" || m["edition"] != "2nd" || m["publisher-place"] != "Cambridge, MA" {
		t.Errorf("CSL = %v", m)
	}
}

func TestWork_Chapter(t *testing.T) {
	r := FromDocument(db.Document{ItemType: "bookSection", Description: "A Chapter", Authors: "Ann Lee", PubYear: "2019", Venue: "The Book", Pages: "10--20"})
	contains(t, "BibTeX", r.BibTeX(), "@incollection{", "booktitle = {The Book}")
	contains(t, "RIS", r.RIS(), "TY  - CHAP", "BT  - The Book")
	if m := cslJSON(t, r); m["type"] != "chapter" || m["container-title"] != "The Book" {
		t.Errorf("CSL = %v", m)
	}
}

// Software online: its version, address and the day it was read.
func TestWork_Software(t *testing.T) {
	r := FromDocument(db.Document{
		ItemType: "computerProgram", Description: "gnss-sdr", PubYear: "2024", Version: "0.0.19",
		SourceURL: "https://github.com/gnss-sdr/gnss-sdr", AccessDate: "2025-01-02",
	})
	contains(t, "BibTeX", r.BibTeX(), "@misc{", "version   = {0.0.19}", "url       = {https://github.com/gnss-sdr/gnss-sdr}", "urldate   = {2025-01-02}")
	contains(t, "RIS", r.RIS(), "TY  - COMP", "ET  - 0.0.19", "Y2  - 2025/01/02/")
	m := cslJSON(t, r)
	if m["type"] != "software" || m["version"] != "0.0.19" || m["accessed"] == nil {
		t.Errorf("CSL = %v", m)
	}
}

// A paper typed by the library keeps the entry type its record gave it.
func TestWork_PaperKeepsItsRecordType(t *testing.T) {
	r := FromDocument(db.Document{ItemType: "journalArticle", Description: "P", PubYear: "2020", RawBibtex: "@inproceedings{k, booktitle = {CCS}}"})
	if r.Type != "inproceedings" {
		t.Errorf("type = %q", r.Type)
	}
	if m := cslJSON(t, r); m["type"] != "paper-conference" {
		t.Errorf("CSL type = %v", m["type"])
	}
	untyped := FromDocument(db.Document{ItemType: "conferencePaper", Description: "P", PubYear: "2020"})
	if untyped.Type != "inproceedings" {
		t.Errorf("an untyped record's type = %q, want the item type's", untyped.Type)
	}
}

// Every item type the library knows is written somehow, and as a CSL type a
// processor knows.
func TestEveryItemTypeIsWritten(t *testing.T) {
	for _, info := range db.ItemTypes {
		if info.Kind == db.KindWeb {
			continue
		}
		if _, ok := itemFormats[info.ID]; !ok {
			t.Errorf("%s has no format mapping", info.ID)
		}
	}
}

// A talk imported from Zotero carries its meeting as both venue and event:
// it is printed once, as the event, and never as a journal.
func TestWork_TalkVenueOnce(t *testing.T) {
	r := FromDocument(db.Document{
		ItemType: "presentation", Description: "Fast Things", Authors: "Jane Smith", PubYear: "2024",
		Venue: "FOSDEM 2024", WorkFields: map[string]string{"event-title": "FOSDEM 2024"},
	})
	contains(t, "BibTeX", r.BibTeX(), "howpublished = {FOSDEM 2024}")
	absent(t, "BibTeX", r.BibTeX(), "journal")
	m := cslJSON(t, r)
	if _, ok := m["container-title"]; ok || m["event-title"] != "FOSDEM 2024" {
		t.Errorf("CSL = %v", m)
	}
	// Typed by hand: the venue is the meeting.
	r = FromDocument(db.Document{ItemType: "presentation", Description: "Fast Things", PubYear: "2024", Venue: "FOSDEM 2024"})
	contains(t, "BibTeX", r.BibTeX(), "howpublished = {FOSDEM 2024}")
	absent(t, "BibTeX", r.BibTeX(), "journal")
}

// A dataset's repository is not a journal.
func TestWork_DatasetNoJournal(t *testing.T) {
	r := FromDocument(db.Document{ItemType: "dataset", Description: "Corpus", PubYear: "2023", Venue: "Zenodo"})
	absent(t, "BibTeX", r.BibTeX(), "journal")
}
