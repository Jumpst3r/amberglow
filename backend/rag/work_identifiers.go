package rag

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/Jumpst3r/amberglow/backend/crossref"
	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
)

// Identifier lookups for works that are not papers.
//
// A report, standard or book often carries an identifier with an
// authoritative record behind it: a DOI printed on its pages (NIST
// publications, OSTI reports, book chapters), an RFC number (every RFC has a
// Crossref DOI, 10.17487/RFCnnnn), an ISBN (books registered with Crossref).
// The record is better than anything read off the pages, so it replaces what
// the model read (field source "pdf") and fills what is empty; what the owner
// set, and what an import brought, stay. Only Crossref is asked, the source
// the paper pipeline already uses.

// crossrefISBNLookup is the Crossref ISBN query, swappable in tests.
var crossrefISBNLookup = func(ctx context.Context, isbn string) ([]json.RawMessage, error) {
	return crossref.DefaultClient.WorksByISBN(ctx, isbn, 10)
}

// rfcNumberPattern reads an RFC number as the extractor stores it.
var rfcNumberPattern = regexp.MustCompile(`(?i)^\s*RFC\s*0*(\d{1,5})\s*$`)

// rfcDOI is the DOI of an RFC: the RFC Editor registers every RFC with
// Crossref under 10.17487.
func rfcDOI(number string) string {
	m := rfcNumberPattern.FindStringSubmatch(number)
	if m == nil {
		return ""
	}
	n, err := strconv.Atoi(m[1])
	if err != nil || n == 0 {
		return ""
	}
	return fmt.Sprintf("10.17487/RFC%04d", n)
}

// workIDCandidate is a DOI to look up, and whether its record must be checked
// against the document's title before it is used.
type workIDCandidate struct {
	DOI    string
	Verify bool
	From   string // for the log: "row", "rfc", "pages"
}

// workIDCandidates are the DOIs worth asking Crossref about for a work, most
// trustworthy first. The row's own DOI was set deliberately (an import, the
// owner); one derived from an RFC number or found on the pages may belong to
// something else, so its record has to agree on the title.
func workIDCandidates(doc *db.Document, pageText string) []workIDCandidate {
	var out []workIDCandidate
	seen := map[string]bool{}
	add := func(doi string, verify bool, from string) {
		doi = normalizeRefDOI(doi)
		if doi == "" || seen[strings.ToLower(doi)] {
			return
		}
		seen[strings.ToLower(doi)] = true
		out = append(out, workIDCandidate{DOI: doi, Verify: verify, From: from})
	}
	add(doc.DOI, false, "row")
	if doc.ItemType == "standard" || doc.ItemType == "" || doc.ItemType == "document" || doc.ItemType == "report" {
		add(rfcDOI(doc.Number), true, "rfc")
	}
	add(ExtractDOIFromText(pageText), true, "pages")
	return out
}

// workTitlesAgree reports whether a record's title is the document's: close
// enough by edit distance, or the same title with or without its subtitle. A
// document with no title cannot be checked, so nothing agrees with it.
func workTitlesAgree(ours, theirs string) bool {
	a, b := NormalizeTitle(ours), NormalizeTitle(theirs)
	if a == "" || b == "" {
		return false
	}
	return titleSimilarity(a, b) >= minTitleSimilarity || isSubtitleVariant(ours, theirs)
}

// EnrichWorkFromIdentifiers looks a non-paper's identifiers up on Crossref
// and, for the first record that is this work, applies it (see
// applyWorkRecord). pageText is the raw first-page text, for a DOI printed
// there. Returns whether a record was applied.
func EnrichWorkFromIdentifiers(ctx context.Context, jobID, docID, pageText string) bool {
	doc, err := db.GetDocument(docID)
	if err != nil || doc == nil || doc.IsWebPage() {
		return false
	}
	for _, c := range workIDCandidates(doc, pageText) {
		raw, err := crossrefLookup(ctx, c.DOI)
		if err != nil {
			logging.Ctx(ctx).Warnf("[enrich %s] crossref %s (%s) for %s: %v", jobID, c.DOI, c.From, docID, err)
			continue
		}
		if raw == nil {
			continue
		}
		var item crossref.CSLItem
		if err := json.Unmarshal(raw, &item); err != nil {
			continue
		}
		if c.Verify && !workTitlesAgree(doc.Description, item.Title) {
			logging.Ctx(ctx).Infof("[enrich %s] crossref %s (%s) is %q, not %q; not used", jobID, c.DOI, c.From, item.Title, doc.Description)
			continue
		}
		if item.DOI == "" {
			item.DOI = c.DOI
		}
		applyWorkRecord(ctx, jobID, doc, raw, item)
		return true
	}

	if isbn := normalizeISBN(doc.WorkFields["ISBN"]); isbn != "" {
		items, err := crossrefISBNLookup(ctx, isbn)
		if err != nil {
			logging.Ctx(ctx).Warnf("[enrich %s] crossref ISBN %s for %s: %v", jobID, isbn, docID, err)
			return false
		}
		if raw, item, ok := pickISBNRecord(doc, items); ok {
			applyWorkRecord(ctx, jobID, doc, raw, item)
			return true
		}
	}
	return false
}

// pickISBNRecord chooses, of the records registered under a book's ISBN, the
// one for the work itself: the whole book for a book, the chapter whose
// title agrees for a chapter. The title has to agree either way: an ISBN
// printed in a report may be another book's.
func pickISBNRecord(doc *db.Document, items []json.RawMessage) (json.RawMessage, crossref.CSLItem, bool) {
	wantBook := doc.ItemType != "bookSection"
	for _, raw := range items {
		var item crossref.CSLItem
		if json.Unmarshal(raw, &item) != nil {
			continue
		}
		isBook := item.Type == "book"
		if isBook != wantBook || !workTitlesAgree(doc.Description, item.Title) {
			continue
		}
		return raw, item, true
	}
	return nil, crossref.CSLItem{}, false
}

// workRecordFields maps a record onto the facts it can give a work of the
// given type, keyed as db.FieldSources. A fact the type does not have is left
// out, except title, authors, date and DOI, which every work has.
func workRecordFields(item crossref.CSLItem, itemType string) map[string]string {
	out := map[string]string{
		"description": strings.TrimSpace(item.Title),
		"doi":         normalizeRefDOI(item.DOI),
	}
	if date := cslDateISO(item); date != "" {
		out["pub_date"] = date
	}
	typed := map[string]string{
		"publisher":       item.Publisher,
		"venue":           item.ContainerTitle,
		"volume":          item.Volume,
		"pages":           item.Page,
		"publisher-place": item.PublisherPlace,
		"edition":         item.Edition,
		"ISBN":            normalizeISBN(item.ISBN),
	}
	if itemType == "magazineArticle" || itemType == "newspaperArticle" {
		typed["number"] = item.Issue
	}
	for k, v := range typed {
		if v = strings.TrimSpace(v); v != "" && db.TypeHasField(itemType, k) {
			out[k] = v
		}
	}
	for k, v := range out {
		if v == "" {
			delete(out, k)
		}
	}
	return out
}

// cslDateISO is a record's issued date as ISO ("2022", "2022-06",
// "2022-06-08"), or "".
func cslDateISO(item crossref.CSLItem) string {
	if item.Issued == nil || len(item.Issued.DateParts) == 0 {
		return ""
	}
	p := item.Issued.DateParts[0]
	switch {
	case len(p) >= 3 && p[1] > 0 && p[2] > 0:
		return fmt.Sprintf("%04d-%02d-%02d", p[0], p[1], p[2])
	case len(p) >= 2 && p[1] > 0:
		return fmt.Sprintf("%04d-%02d", p[0], p[1])
	case len(p) >= 1 && p[0] > 0:
		return fmt.Sprintf("%04d", p[0])
	}
	return ""
}

// applyWorkRecord writes a Crossref record onto a work: it caches the record
// (raw_csl, which citations read), types an untyped or generic row from it,
// and sets every fact the record gives that a machine may write
// (db.Document.MachineMayWrite: empty, or read off the pages), recording
// Crossref as their source. The authors are replaced the same way, from the
// record's names, unless a person or an import named them.
func applyWorkRecord(ctx context.Context, jobID string, doc *db.Document, raw json.RawMessage, item crossref.CSLItem) {
	id := doc.ID
	if err := db.SetDocumentRawCSL(id, string(raw)); err != nil {
		logging.Ctx(ctx).Errorf("[enrich %s] store crossref record for %s: %v", jobID, id, err)
	}

	itemType := doc.ItemType
	if itemType == "" || itemType == "document" {
		if t := db.ItemTypeFromCSLRecord(item.Type, item.ContainerTitle); t != "" && !db.IsPaperItemType(t) {
			if err := db.SetDocumentItemType(id, t); err != nil {
				logging.Ctx(ctx).Errorf("[enrich %s] type %s from crossref: %v", jobID, id, err)
			} else {
				itemType = t
			}
		}
	}

	cols, work := map[string]string{}, map[string]string{}
	var written []string
	for k, v := range workRecordFields(item, itemType) {
		if !doc.MachineMayWrite(k) {
			continue
		}
		if strings.TrimSpace(doc.FieldValue(k)) == v {
			// The record agrees with what was read off the pages: nothing
			// to write, and nothing left for the owner to check.
			if doc.FieldSources[k] == db.FieldSourcePDF {
				written = append(written, k)
			}
			continue
		}
		if _, ok := db.WorkFieldKeys[k]; ok {
			work[k] = v
		} else {
			cols[k] = v
		}
		written = append(written, k)
	}
	if d, ok := cols["pub_date"]; ok {
		cols["pub_year"] = d[:4]
		written = append(written, "pub_year")
	}
	if len(cols) > 0 {
		if err := db.UpdateDocumentFields(id, cols); err != nil {
			logging.Ctx(ctx).Errorf("[enrich %s] apply crossref record to %s: %v", jobID, id, err)
			return
		}
	}
	if len(work) > 0 {
		if norm, bad := db.NormalizeWorkFields(work); bad == "" {
			if err := db.UpdateDocumentWorkFields(id, norm); err != nil {
				logging.Ctx(ctx).Errorf("[enrich %s] apply crossref work fields to %s: %v", jobID, id, err)
			}
		}
	}

	if creators := creatorsFromCSL(item); len(creators) > 0 && doc.MachineMayWrite("authors") && onlyParsedCreators(id) {
		if replaced, err := db.ReplaceCreatorsFromSource(id, creators, db.CreatorSourceCrossref); err != nil {
			logging.Ctx(ctx).Errorf("[enrich %s] store crossref creators for %s: %v", jobID, id, err)
		} else if replaced {
			written = append(written, "authors")
			if after, err := db.GetDocument(id); err == nil && after != nil {
				if err := db.EnqueuePayloadUpdate(id, "authors", after.Authors); err != nil {
					logging.Ctx(ctx).Errorf("[enrich %s] queue authors payload for %s: %v", jobID, id, err)
				}
			}
		}
	}
	if title, ok := cols["description"]; ok {
		if err := db.EnqueuePayloadUpdate(id, "description", title); err != nil {
			logging.Ctx(ctx).Errorf("[enrich %s] queue title payload for %s: %v", jobID, id, err)
		}
	}

	if err := db.MarkFieldSources(id, written, db.FieldSourceCrossref); err != nil {
		logging.Ctx(ctx).Errorf("[enrich %s] record crossref sources on %s: %v", jobID, id, err)
	}
	logging.Ctx(ctx).Infof("[enrich %s] applied crossref %s to %s: %v", jobID, item.DOI, id, written)
}
