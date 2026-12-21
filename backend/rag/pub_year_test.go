package rag

import (
	"testing"

	"github.com/Jumpst3r/amberglow/backend/db"
)

func TestVenueYear(t *testing.T) {
	for venue, want := range map[string]int{
		"2010 IEEE Symposium on Security and Privacy":             2010,
		"Proceedings of the 2021 ACM SIGSAC Conference, CCS 2021": 2021,
		"Nature":                        0,
		"IEEE Std 802.11-2020 and 2016": 0, // two years: no claim
		"Volume 1234":                   0,
	} {
		if got := venueYear(venue); got != want {
			t.Errorf("venueYear(%q) = %d, want %d", venue, got, want)
		}
	}
}

// "Bootstrapping Trust in Commodity Computers" (Parno, McCune, Perrig;
// 10.1109/SP.2010.32) was shown as a 2026 paper: the year of the IEEE Xplore
// download stamp, read off its pages, which the Crossref record only filled
// around.
func bootstrappingTrust() db.Document {
	return db.Document{
		Description: "Bootstrapping Trust in Commodity Computers",
		Authors:     "Bryan Parno, Jonathan M. McCune, Adrian Perrig",
		DOI:         "10.1109/sp.2010.32",
		Venue:       "2010 IEEE Symposium on Security and Privacy",
		PubYear:     "2026",
		PubDate:     "2026-12-10",
	}
}

func TestShouldReplaceYear(t *testing.T) {
	pdf := bootstrappingTrust()
	pdf.FieldSources = map[string]string{"pub_date": db.FieldSourcePDF}
	if !shouldReplaceYear(&pdf, "2010") {
		t.Error("a year read off the pages was kept over the record's")
	}

	marked := bootstrappingTrust()
	marked.Venue, marked.PubDate = "", ""
	marked.FieldSources = map[string]string{"pub_year": db.FieldSourcePDF}
	if !shouldReplaceYear(&marked, "2010") {
		t.Error("a year marked as read off the pages was kept")
	}

	// Unknown provenance, but later than the venue's own year while the
	// record agrees with the venue.
	unknown := bootstrappingTrust()
	unknown.PubDate = ""
	if !shouldReplaceYear(&unknown, "2010") {
		t.Error("a year contradicting its venue was kept")
	}
	if shouldReplaceYear(&unknown, "2027") {
		t.Error("replaced by a record that disagrees with the venue too")
	}

	noVenue := unknown
	noVenue.Venue = ""
	if shouldReplaceYear(&noVenue, "2010") {
		t.Error("a year of unknown source replaced with nothing contradicting it")
	}

	user := bootstrappingTrust()
	user.FieldSources = map[string]string{"pub_date": db.FieldSourcePDF, "pub_year": db.FieldSourceUser}
	if shouldReplaceYear(&user, "2010") {
		t.Error("the owner's year was replaced")
	}

	dblp := bootstrappingTrust()
	dblp.FieldSources = map[string]string{"pub_date": db.FieldSourcePDF}
	dblp.DblpRec = "conf/sp/ParnoMP10"
	if shouldReplaceYear(&dblp, "2011") {
		t.Error("a DBLP-matched paper's year was replaced")
	}

	same := bootstrappingTrust()
	same.PubYear = "2010"
	same.FieldSources = map[string]string{"pub_year": db.FieldSourcePDF}
	if shouldReplaceYear(&same, "2010") {
		t.Error("nothing to change, still replaced")
	}
	empty := bootstrappingTrust()
	empty.PubYear = ""
	if shouldReplaceYear(&empty, "2010") {
		t.Error("an empty year is the fill's, not a replacement")
	}
}
