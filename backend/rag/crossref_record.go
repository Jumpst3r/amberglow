package rag

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/Jumpst3r/amberglow/backend/crossref"
	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
)

// noCrossrefRecord is stored in raw_csl when Crossref has no record for the
// DOI, so the lookup is not repeated on every citation.
const noCrossrefRecord = "{}"

// crossrefLookup is the Crossref call, swappable in tests.
var crossrefLookup = func(ctx context.Context, doi string) (json.RawMessage, error) {
	return crossref.DefaultClient.WorkCSL(ctx, doi)
}

// StoreCrossrefRecord looks a document's DOI up on Crossref and caches the
// record, as CSL-JSON, in documents.raw_csl. Returns whether a record was
// stored.
//
// The cache is what the citation pipeline back-fills from: the row stays the
// source of truth. Beyond caching, the record also completes the row, but only
// where it is empty, the same rule every upstream source follows here:
//
//   - bibliographic columns the row leaves blank (venue, year, volume, …);
//   - the creators, when the only names the paper has were parsed out of an
//     author string. A DBLP record's names, or a person's edits, stay.
//
// The year is the exception: one read off the pages, or later than the year
// the venue names, is replaced by the record's (see replaceWeakYear).
//
// A transient failure leaves raw_csl empty so a later pass retries; a DOI
// Crossref does not know is recorded as looked up.
func StoreCrossrefRecord(ctx context.Context, docID, doi string) bool {
	doi = normalizeRefDOI(doi)
	if docID == "" || doi == "" {
		return false
	}
	// An arXiv DOI is DataCite's, never Crossref's: arXiv's own API is the
	// record for it, and the only source of its primary subject class.
	lookup, source := crossrefLookup, "crossref"
	if id := arxivIDFromDOI(doi); id != "" {
		lookup = func(ctx context.Context, _ string) (json.RawMessage, error) { return arxivLookup(ctx, id) }
		source = "arxiv"
	}
	raw, err := lookup(ctx, doi)
	if err != nil {
		logging.Ctx(ctx).Errorf("[%s] lookup %s for doc %s: %v", source, doi, docID, err)
		return false
	}
	if raw == nil {
		if err := db.SetDocumentRawCSL(docID, noCrossrefRecord); err != nil {
			logging.Ctx(ctx).Errorf("[crossref] mark doc %s as looked up: %v", docID, err)
		}
		return false
	}
	if err := db.SetDocumentRawCSL(docID, string(raw)); err != nil {
		logging.Ctx(ctx).Errorf("[crossref] store record for doc %s: %v", docID, err)
		return false
	}

	var item crossref.CSLItem
	if err := json.Unmarshal(raw, &item); err != nil {
		return true
	}
	fields := rowFieldsFromCSL(item)
	if source == "arxiv" {
		// The repository is not a publisher: in a BibTeX entry it would print
		// as one. The citation names arXiv through eprint/archiveprefix.
		delete(fields, "publisher")
	}
	if err := db.FillEmptyDocumentFields(docID, fields); err != nil {
		logging.Ctx(ctx).Errorf("[crossref] fill metadata for doc %s: %v", docID, err)
	}
	// The one column a record may correct rather than only fill: a year read
	// off the pages, or one later than the venue's own (see replaceWeakYear).
	yearSource := db.FieldSourceCrossref
	if source == "arxiv" {
		yearSource = db.FieldSourceIndex
	}
	replaceWeakYear(ctx, source, docID, item.Year(), cslDateISO(item), yearSource)
	if creators := creatorsFromCSL(item); len(creators) > 0 && onlyParsedCreators(docID) {
		if _, err := db.ReplaceCreatorsFromSource(docID, creators, db.CreatorSourceCrossref); err != nil {
			logging.Ctx(ctx).Errorf("[crossref] store creators for doc %s: %v", docID, err)
		}
	}
	return true
}

// rowFieldsFromCSL maps a record onto the document columns it can fill.
func rowFieldsFromCSL(item crossref.CSLItem) map[string]string {
	fields := map[string]string{
		"venue":     item.ContainerTitle,
		"pub_year":  item.Year(),
		"volume":    item.Volume,
		"number":    item.Issue,
		"pages":     item.Page,
		"publisher": item.Publisher,
	}
	switch item.Type {
	case "article-journal":
		fields["venue_type"] = "journal"
	case "paper-conference":
		fields["venue_type"] = "conference"
	case "book", "chapter":
		fields["venue_type"] = "book"
	case "thesis":
		fields["venue_type"] = "thesis"
	}
	return fields
}

func creatorsFromCSL(item crossref.CSLItem) []db.Creator {
	var out []db.Creator
	add := func(names []crossref.CSLName, role string) {
		for i, n := range names {
			c := db.Creator{Position: i, Role: role, Given: n.Given, Family: n.Family, Literal: n.Literal}
			// The creators table carries a suffix at the end of the family
			// name (see bibgen.creatorsToAuthors).
			if n.Suffix != "" && c.Family != "" {
				c.Family += ", " + n.Suffix
			}
			out = append(out, c)
		}
	}
	add(item.Author, db.RoleAuthor)
	add(item.Editor, db.RoleEditor)
	add(item.Translator, db.RoleTranslator)
	return out
}

// onlyParsedCreators reports whether a document's names are no better than a
// parse of its author string: none at all, or every row from the parser.
func onlyParsedCreators(docID string) bool {
	existing, err := db.ListCreators(docID)
	if err != nil {
		return false
	}
	for _, c := range existing {
		if strings.TrimSpace(c.Source) != db.CreatorSourceParsed {
			return false
		}
	}
	return true
}
