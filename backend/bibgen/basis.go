package bibgen

import (
	"strings"

	"github.com/Jumpst3r/amberglow/backend/db"
)

// Basis says what a document's citation rests on, from strongest to weakest.
type Basis string

const (
	// BasisDblp: the paper is matched to a DBLP record and its entry is cached.
	BasisDblp Basis = "dblp"
	// BasisImport: a typed BibTeX entry imported with the paper.
	BasisImport Basis = "import"
	// BasisCrossref: the Crossref record for the paper's DOI is cached.
	BasisCrossref Basis = "crossref"
	// BasisDOI: the paper has a DOI, and what the citation indexes said about
	// it filled the row, but there is no full record (a DataCite DOI, say).
	BasisDOI Basis = "doi"
	// BasisEdited: no upstream record, but a person entered the author names.
	BasisEdited Basis = "edited"
	// BasisWeb: a web page, cited from its address and what the reader or
	// their Zotero library recorded about it. No index holds web pages, so
	// nothing stronger exists, and nothing was guessed off a PDF either.
	BasisWeb Basis = "web"
	// BasisExtracted: nothing but what was read off the PDF — a title and an
	// author string the parser split into names. The citation is a best guess.
	BasisExtracted Basis = "extracted"
)

// HeaderCitationBasis carries a single document's Basis on its bib response.
const HeaderCitationBasis = "X-Citation-Basis"

// BasisOf classifies what a document's citation is grounded on. Only
// BasisExtracted means nothing upstream or human stands behind it.
func BasisOf(d db.Document) Basis {
	if d.IsWebPage() {
		return BasisWeb
	}
	entry := parseEntry(d.RawBibtex)
	typed := entry.entryType != "" && entry.entryType != "misc"
	switch {
	case typed && strings.TrimSpace(d.DblpRec) != "":
		return BasisDblp
	case typed:
		return BasisImport
	}
	if csl := strings.TrimSpace(d.RawCSL); csl != "" && csl != "{}" {
		return BasisCrossref
	}
	if strings.TrimSpace(d.DOI) != "" {
		return BasisDOI
	}
	for _, c := range d.Creators {
		if c.Source == db.CreatorSourceUser {
			return BasisEdited
		}
	}
	return BasisExtracted
}
