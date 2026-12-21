package rag

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/Jumpst3r/amberglow/backend/crossref"
	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
)

// ── The owner changing a paper's DOI ──────────────────────────
//
// A DOI found by a title search can be another work's. Correcting or clearing
// it by hand has to take with it what was fetched for it, or the wrong
// record's journal, volume and publisher keep turning up in every citation:
// the row's columns were filled from it, and the citation falls back to the
// cached record wherever a column is empty.

// recordSources are the field sources that mean "from the record of the DOI
// the paper carried".
var recordSources = map[string]bool{db.FieldSourceCrossref: true, db.FieldSourceIndex: true}

// DOIChanged reports whether newDOI names another DOI than oldDOI, ignoring
// case and a doi.org prefix.
func DOIChanged(oldDOI, newDOI string) bool {
	return normalizeRefDOI(oldDOI) != normalizeRefDOI(newDOI)
}

// fieldsFromOldRecord lists the columns of before whose value came from the
// record cached for its DOI: marked as that record's, or holding exactly what
// the record gives. A column in keep (what the owner set in the same edit),
// one the owner set or confirmed earlier, and one that agrees with the paper's
// DBLP or typed BibTeX entry are left alone.
func fieldsFromOldRecord(before *db.Document, keep map[string]bool) []string {
	var record map[string]string
	if raw := strings.TrimSpace(before.RawCSL); raw != "" && raw != noCrossrefRecord {
		var item crossref.CSLItem
		if json.Unmarshal([]byte(raw), &item) == nil {
			record = rowFieldsFromCSL(item)
			if d := cslDateISO(item); d != "" {
				record["pub_date"] = d
			}
		}
	}
	var entry *db.BibtexMeta
	if HasAuthoritativeRecord(before) {
		entry = ParseBibtex(before.RawBibtex)
	}
	current := map[string]string{
		"venue": before.Venue, "venue_type": before.VenueType, "pub_year": before.PubYear,
		"pub_date": before.PubDate, "volume": before.Volume, "number": before.Number,
		"pages": before.Pages, "publisher": before.Publisher,
	}
	fromEntry := func(col, v string) bool {
		if entry == nil {
			return false
		}
		var e string
		switch col {
		case "venue":
			e = entry.Venue
		case "venue_type":
			e = entry.VenueType
		case "pub_year":
			e = entry.PubYear
		case "volume":
			e = entry.Volume
		case "number":
			e = entry.Number
		case "pages":
			e = entry.Pages
		case "publisher":
			e = entry.Publisher
		}
		return e != "" && strings.EqualFold(strings.TrimSpace(e), v)
	}

	var out []string
	for col, v := range current {
		v = strings.TrimSpace(v)
		if v == "" || keep[col] || before.FieldSources[col] == db.FieldSourceUser {
			continue
		}
		// The year and its date go together: one the owner set keeps both.
		if (col == "pub_year" || col == "pub_date") &&
			(keep["pub_year"] || keep["pub_date"] || before.FieldSources["pub_year"] == db.FieldSourceUser || before.FieldSources["pub_date"] == db.FieldSourceUser) {
			continue
		}
		if fromEntry(col, v) {
			continue
		}
		marked := recordSources[before.FieldSources[col]]
		same := record != nil && strings.TrimSpace(record[col]) != "" && strings.TrimSpace(record[col]) == v
		if marked || same {
			out = append(out, col)
		}
	}
	return out
}

// ForgetOldDOI drops what was fetched for a paper's DOI once its owner has
// replaced or cleared it: the bibliographic facts taken from that DOI's record
// (see fieldsFromOldRecord), the cached record itself, the references and the
// cited-by data. A new DOI's record and citation data are then fetched in the
// background, as for an accepted published version.
//
// before is the row as it was before the edit; keep names the fields the same
// edit set, which stay. A no-op when the DOI did not change.
func ForgetOldDOI(ctx context.Context, before *db.Document, newDOI string, keep map[string]bool) error {
	if before == nil || !DOIChanged(before.DOI, newDOI) {
		return nil
	}
	if normalizeRefDOI(before.DOI) != "" {
		if cols := fieldsFromOldRecord(before, keep); len(cols) > 0 {
			if err := db.ClearDocumentRecordFields(before.ID, cols); err != nil {
				return err
			}
			logging.Ctx(ctx).Infof("[doi-edit] doc %s: cleared %v taken from the record of %s", before.ID, cols, before.DOI)
		}
		if err := db.ClearCitationIndexData(before.ID); err != nil {
			return err
		}
	}
	if doi := normalizeRefDOI(newDOI); doi != "" {
		refreshAfterUpgrade(before.ID, before.UserID, doi)
	}
	return nil
}
