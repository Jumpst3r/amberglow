package rag

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Jumpst3r/amberglow/backend/crossref"
	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/dedup"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/reqlog"
)

// ErrReferenceNotFound means no enabled source knows the DOI well enough to
// give it a title, so there is nothing worth putting in the library.
var ErrReferenceNotFound = errors.New("no record found for that DOI")

// DuplicateReferenceError reports that the library already holds the paper a
// DOI names. DocumentID is the copy that is already there.
type DuplicateReferenceError struct {
	DocumentID string
	Title      string
}

func (e *DuplicateReferenceError) Error() string {
	return fmt.Sprintf("already in library as %s", e.DocumentID)
}

// referenceFacts is what AddReferenceByDOI needs before it creates the row: a
// title and author string to show, and the Crossref record when there is one.
type referenceFacts struct {
	Title    string
	Authors  string
	Year     string
	Venue    string
	Abstract string
	CSL      json.RawMessage
}

// lookupReference resolves a DOI to its bibliographic facts. Crossref leads
// because it is the registry most DOIs (ACM, IEEE, Springer, Elsevier) live in
// and its record is the one the citation pipeline caches; OpenAlex and
// OpenCitations fill in when the user switched Crossref off or it has nothing.
// Swappable in tests.
var lookupReference = func(ctx context.Context, doi string, useCrossref, useOC, useOA bool) (referenceFacts, error) {
	var out referenceFacts
	if useCrossref {
		raw, err := crossrefLookup(ctx, doi)
		if err != nil {
			logging.Ctx(ctx).Errorf("[add-reference] crossref %s: %v", doi, err)
		} else if raw != nil {
			var item crossref.CSLItem
			if json.Unmarshal(raw, &item) == nil && strings.TrimSpace(item.Title) != "" {
				out.Title = strings.TrimSpace(item.Title)
				out.Authors = cslAuthorString(item)
				out.Year = item.Year()
				out.Venue = item.ContainerTitle
				out.CSL = raw
				return out, nil
			}
		}
	}
	facts := LookupPaperFacts(ctx, doi, useOC, useOA)
	if strings.TrimSpace(facts.Title) == "" {
		return out, ErrReferenceNotFound
	}
	out.Title = strings.TrimSpace(facts.Title)
	out.Authors = facts.Authors
	out.Year = facts.PubYear
	out.Venue = facts.Venue
	out.Abstract = facts.Abstract
	return out, nil
}

// cslAuthorString renders a record's authors the way documents.authors holds
// them: "Given Family" joined by ", ".
func cslAuthorString(item crossref.CSLItem) string {
	names := make([]string, 0, len(item.Author))
	for _, n := range item.Author {
		name := strings.TrimSpace(strings.TrimSpace(n.Given) + " " + strings.TrimSpace(n.Family))
		if name == "" {
			name = strings.TrimSpace(n.Literal)
		}
		if name != "" {
			names = append(names, name)
		}
	}
	return strings.Join(names, ", ")
}

// AddReferenceByDOI puts a paper in the library from its DOI alone, with no
// PDF: the row is citeable and exportable straight away, and a PDF can be
// attached to it later. Most CS papers (ACM, IEEE) have no open-access copy,
// and refusing to record them until the reader has gone and fetched the file
// keeps them out of the bibliography for no reason.
//
// The slow part of enrichment (DBLP, citation data) runs in the background, as
// it does for an uploaded paper. Returns the new document's id, a
// *DuplicateReferenceError when the paper is already there, or
// ErrReferenceNotFound.
func AddReferenceByDOI(ctx context.Context, userID, userName, rawDOI, collection string) (string, error) {
	doi := normalizeRefDOI(rawDOI)
	if doi == "" || !strings.HasPrefix(doi, "10.") {
		return "", ErrReferenceNotFound
	}

	if matches, err := dedup.Find(dedup.Candidate{DOI: doi}, userID); err != nil {
		return "", fmt.Errorf("duplicate check: %w", err)
	} else {
		for _, m := range matches {
			if m.Signal == "doi" {
				return "", &DuplicateReferenceError{DocumentID: m.DocumentID, Title: m.Description}
			}
		}
	}

	disableOC, _, disableCrossref, disableOA, _ := db.GetIntegrationPrefs(userID)
	facts, err := lookupReference(ctx, doi, !disableCrossref, !disableOC, !disableOA)
	if err != nil {
		return "", err
	}

	// The title is only known now, so the title signal is checked here: a
	// paper uploaded as a PDF whose DOI was never resolved is still the same
	// paper.
	if matches, err := dedup.Find(dedup.Candidate{Title: facts.Title, Authors: dedup.SplitAuthors(facts.Authors)}, userID); err == nil {
		for _, m := range matches {
			if m.Signal == "title_author" {
				return "", &DuplicateReferenceError{DocumentID: m.DocumentID, Title: m.Description}
			}
		}
	}

	collection = strings.TrimSpace(collection)
	doc := &db.Document{
		FileName:        referenceFileName(facts.Title),
		Description:     facts.Title,
		Authors:         facts.Authors,
		UserName:        userName,
		UserID:          userID,
		IsResearchPaper: true,
		Collection:      collection,
		ImportedVia:     "doi",
	}
	if err := db.InsertDocument(doc); err != nil {
		return "", fmt.Errorf("insert reference: %w", err)
	}
	docID := doc.ID

	if collection != "" {
		if colID, err := db.EnsureCollection(userID, collection); err != nil {
			logging.Ctx(ctx).Errorf("[add-reference] resolve collection %q for %s: %v", collection, docID, err)
		} else if colID != "" {
			_ = db.SyncDocumentCollectionID(docID, colID)
			if path, err := db.CollectionPath(colID); err == nil && path != "" && path != collection {
				_ = db.UpdateDocumentFields(docID, map[string]string{"collection": path})
			}
		}
	}

	if err := db.SetDocumentDOI(docID, doi); err != nil {
		logging.Ctx(ctx).Errorf("[add-reference] set DOI on %s: %v", docID, err)
	}
	fields := map[string]string{"pub_year": facts.Year, "venue": facts.Venue}
	if err := db.FillEmptyDocumentFields(docID, fields); err != nil {
		logging.Ctx(ctx).Errorf("[add-reference] fill fields on %s: %v", docID, err)
	}
	if facts.Abstract != "" {
		if err := db.SetDocumentAbstract(docID, facts.Abstract); err != nil {
			logging.Ctx(ctx).Errorf("[add-reference] set abstract on %s: %v", docID, err)
		}
	}
	if len(facts.CSL) > 0 {
		storeCrossrefRaw(docID, facts.CSL)
		// The DOI was given deliberately, so its record says what the work
		// is: a book, a report or a dataset is not looked up as a paper.
		var item struct {
			Type           string          `json:"type"`
			ContainerTitle json.RawMessage `json:"container-title"`
		}
		if json.Unmarshal(facts.CSL, &item) == nil {
			if t := db.ItemTypeFromCSLRecord(item.Type, string(item.ContainerTitle)); t != "" {
				if err := db.SetDocumentItemType(docID, t); err != nil {
					logging.Ctx(ctx).Errorf("[add-reference] set item type on %s: %v", docID, err)
				}
				if !db.IsPaperItemType(t) && t != "report" {
					if err := db.SetDocumentIsResearchPaper(docID, false); err != nil {
						logging.Ctx(ctx).Errorf("[add-reference] unmark research paper %s: %v", docID, err)
					}
				}
			}
		}
	}

	enrichReferenceAsync(docID, userID)
	return docID, nil
}

// enrichReferenceAsync starts EnrichReference in the background. Swappable in
// tests, which have no upstream sources to reach.
var enrichReferenceAsync = func(docID, userID string) {
	logging.Go("rag.EnrichReference", func() { EnrichReference(docID, userID) })
}

// referenceFileName is the file_name of a row with no file. The library shows
// the title, never this; it only has to be recognisably not a PDF.
func referenceFileName(title string) string {
	name := strings.Map(func(r rune) rune {
		switch r {
		case '/', '\\', ':', '*', '?', '"', '<', '>', '|':
			return '_'
		}
		return r
	}, strings.TrimSpace(title))
	if len(name) > 120 {
		name = strings.ToValidUTF8(name[:120], "") // never half a character
	}
	if name == "" {
		name = "untitled"
	}
	return name + ".bib"
}

// storeCrossrefRaw caches an already-fetched Crossref record on the row and
// completes the row from it, as StoreCrossrefRecord does after its own lookup.
func storeCrossrefRaw(docID string, raw json.RawMessage) {
	if err := db.SetDocumentRawCSL(docID, string(raw)); err != nil {
		logging.Errorf("[crossref] store record for doc %s: %v", docID, err)
		return
	}
	var item crossref.CSLItem
	if err := json.Unmarshal(raw, &item); err != nil {
		return
	}
	if err := db.FillEmptyDocumentFields(docID, rowFieldsFromCSL(item)); err != nil {
		logging.Errorf("[crossref] fill metadata for doc %s: %v", docID, err)
	}
	if creators := creatorsFromCSL(item); len(creators) > 0 && onlyParsedCreators(docID) {
		if _, err := db.ReplaceCreatorsFromSource(docID, creators, db.CreatorSourceCrossref); err != nil {
			logging.Errorf("[crossref] store creators for doc %s: %v", docID, err)
		}
	}
}

// EnrichReference runs the parts of ingestion enrichment that need no PDF:
// the DBLP match (which supplies the canonical BibTeX and the venue), the
// references and citers from OpenCitations and OpenAlex, structured creators,
// and the advisory duplicate flag. The summary and artifact scan read the
// paper's text, so they wait until a PDF is attached.
func EnrichReference(docID, userID string) {
	tag := fmt.Sprintf("add-reference doc=%s", docID)
	ctx, cancel := context.WithTimeout(reqlog.WithTag(context.Background(), tag), 5*time.Minute)
	defer cancel()

	doc, err := db.GetDocument(docID)
	if err != nil || doc == nil {
		logging.Ctx(ctx).Errorf("[%s] load: %v", tag, err)
		return
	}
	// A web page, book, dataset or talk is not looked up in the paper
	// indexes: a blog post whose title matches a paper would take that
	// paper's record. Its names and the duplicate check still apply.
	if t, typed := db.LookupItemType(doc.ItemType); typed && t.Kind != db.KindPaper && doc.ItemType != "report" {
		ensureCreators(tag, docID)
		flagPossibleDuplicate(tag, docID, userID)
		return
	}
	disableOC, disableDBLP, _, disableOA, _ := db.GetIntegrationPrefs(userID)
	useOC, useOA := !disableOC, !disableOA

	if !disableDBLP {
		if key := CrossCheckDocument(doc.Description, doc.Authors); key != "" {
			if err := db.SetDocumentDblpRec(docID, key); err != nil {
				logging.Ctx(ctx).Errorf("[%s] set dblp_rec: %v", tag, err)
			} else {
				StoreDblpBibtexMeta(docID, key)
			}
		} else if err := db.MarkDblpChecked(docID); err != nil {
			logging.Ctx(ctx).Errorf("[%s] mark dblp checked: %v", tag, err)
		}
	}

	if doc.DOI != "" && (useOC || useOA) {
		if err := ExtractAndStoreCitations(ctx, docID, userID, doc.DOI, useOC, useOA); err != nil {
			logging.Ctx(ctx).Errorf("[%s] citations: %v", tag, err)
		}
	}

	ensureCreators(tag, docID)
	flagPossibleDuplicate(tag, docID, userID)
}
