package rag

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/Jumpst3r/amberglow/backend/bibgen"
	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
)

// ── Which publication year to believe ─────────────────────────
//
// A year read off a paper's pages is the weakest one it can have: the model
// reading them can take a publisher's "Downloaded on December 10, 2026" stamp,
// or the date of an arXiv paper's latest version, for the publication date.
// Upstream records of the paper's DOI (Crossref, the citation indexes) only
// fill empty columns, so such a year used to stay even once the paper's own
// record said otherwise. A year that came from the pages, or one that is later
// than the year its own venue names, now gives way to the record's.
//
// What a person entered or confirmed, and a DBLP record or typed BibTeX
// entry, is never replaced here.

// venueYearPattern finds a plausible four-digit year in a venue name.
var venueYearPattern = regexp.MustCompile(`\b(1[89]\d\d|20\d\d)\b`)

// venueYear is the year a venue's name states ("2010 IEEE Symposium on
// Security and Privacy", "Proceedings of NeurIPS 2021"), or 0 when it names
// none or more than one.
func venueYear(venue string) int {
	var year int
	for _, m := range venueYearPattern.FindAllString(venue, -1) {
		y, _ := strconv.Atoi(m)
		if year != 0 && y != year {
			return 0
		}
		year = y
	}
	return year
}

// atoiYear reads a stored year ("2010"), 0 when it is not one.
func atoiYear(s string) int {
	s = strings.TrimSpace(s)
	if len(s) < 4 {
		return 0
	}
	y, err := strconv.Atoi(s[:4])
	if err != nil || y < 1000 {
		return 0
	}
	return y
}

// yearFromPages reports whether a row's year was read off its pages: marked so
// itself, or the year of a publication date that was.
func yearFromPages(d *db.Document) bool {
	if d.FieldSources["pub_year"] == db.FieldSourcePDF {
		return true
	}
	if d.FieldSources["pub_date"] != db.FieldSourcePDF {
		return false
	}
	pd := bibgen.ParseDate(d.PubDate)
	return pd.Year > 0 && pd.Year == atoiYear(d.PubYear)
}

// yearContradictsVenue reports whether a row's year is later than the year
// its venue names, while the record's year agrees with the venue: a paper of
// the "2010 IEEE Symposium on Security and Privacy" that says 2026.
func yearContradictsVenue(d *db.Document, recordYear int) bool {
	vy := venueYear(d.Venue)
	if vy == 0 {
		return false
	}
	return atoiYear(d.PubYear) > vy+1 && recordYear >= vy-1 && recordYear <= vy+1
}

// shouldReplaceYear reports whether an upstream record's year should replace
// the year a row holds.
func shouldReplaceYear(d *db.Document, recordYear string) bool {
	ry := atoiYear(recordYear)
	cur := atoiYear(d.PubYear)
	if ry == 0 || cur == 0 || cur == ry {
		// Nothing to replace (an empty year is filled by the caller's own
		// fill-empty rule), or nothing would change.
		return false
	}
	if d.FieldSources["pub_year"] == db.FieldSourceUser || d.FieldSources["pub_date"] == db.FieldSourceUser {
		return false
	}
	if HasAuthoritativeRecord(d) {
		return false
	}
	return yearFromPages(d) || yearContradictsVenue(d, ry)
}

// replaceWeakYear writes an upstream record's year (and full date, when it
// has one) over a row's year when shouldReplaceYear says the row's is the
// weaker, and records source as where it came from. The publication date goes
// too when it was the pages' guess: a date of another year left behind would
// contradict the year it sits beside.
func replaceWeakYear(ctx context.Context, tag, docID, recordYear, recordDate, source string) {
	d, err := db.GetDocument(docID)
	if err != nil || d == nil {
		return
	}
	if !shouldReplaceYear(d, recordYear) {
		return
	}
	year := fmt.Sprint(atoiYear(recordYear))
	fields := map[string]string{"pub_year": year}
	marked := []string{"pub_year"}
	if strings.TrimSpace(d.PubDate) != "" && d.FieldSources["pub_date"] != db.FieldSourceUser {
		date := ""
		if pd := bibgen.ParseDate(recordDate); pd.Year == atoiYear(recordYear) {
			date = pd.ISO()
		}
		fields["pub_date"] = date
		if date != "" {
			marked = append(marked, "pub_date")
		}
	}
	if err := db.UpdateDocumentFields(docID, fields); err != nil {
		logging.Ctx(ctx).Errorf("[%s] correct year of doc %s: %v", tag, docID, err)
		return
	}
	if err := db.MarkFieldSources(docID, marked, source); err != nil {
		logging.Ctx(ctx).Errorf("[%s] record year source on doc %s: %v", tag, docID, err)
	}
	logging.Ctx(ctx).Infof("[%s] doc %s: year %s replaced by %s from %s", tag, docID, d.PubYear, year, source)
}
