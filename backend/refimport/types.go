// Package refimport ingests BibTeX (.bib) and RIS (.ris) reference files
// exported from any reference manager (Mendeley, EndNote, Zotero, Papers,
// etc.) into the user's library. The flow mirrors the zotero package:
//
//  1. The api tier stages the upload and enqueues a job.
//  2. The worker (StartWorker) parses the file into RefEntry rows and runs
//     duplicate detection across DOI, normalised title+author, and PDF
//     content hash.
//  3. Entries with matches block the job in the "awaiting_review" stage
//     until the user posts resolutions through the api tier.
//  4. The worker resumes and creates documents for entries whose
//     resolution is import-worthy (skip / merge / replace / keep_both).
package refimport

import "github.com/Jumpst3r/amberglow/backend/dedup"

// JobType is the jobs.type value used for refimport jobs. The api tier
// writes this when enqueueing, the worker watches for it.
const JobType = "refimport"

// RefEntry is the unified bibliographic record produced by both parsers.
// All string fields are trimmed and free of LaTeX/RIS escapes by the time
// this struct is persisted.
type RefEntry struct {
	Title     string `json:"title"`
	Abstract  string `json:"abstract,omitempty"`
	Venue     string `json:"venue,omitempty"`
	VenueType string `json:"venue_type,omitempty"` // "journal" | "conference" | other
	// ItemType is the kind of work in the library's vocabulary ("report",
	// "book", "webpage"; see db.ItemTypes), "" when the file did not say.
	ItemType string `json:"item_type,omitempty"`
	// AccessDate is when a web page was read (biblatex urldate, RIS Y2).
	AccessDate  string   `json:"access_date,omitempty"`
	Publisher   string   `json:"publisher,omitempty"`
	Year        string   `json:"year,omitempty"`
	Pages       string   `json:"pages,omitempty"`
	Volume      string   `json:"volume,omitempty"`
	Number      string   `json:"number,omitempty"`
	DOI         string   `json:"doi,omitempty"`
	ArxivID     string   `json:"arxiv_id,omitempty"`
	URL         string   `json:"url,omitempty"`
	Authors     []string `json:"authors,omitempty"`
	Tags        []string `json:"tags,omitempty"`
	CitationKey string   `json:"citation_key,omitempty"` // BibTeX @article{KEY,...}
	// AttachmentPath is a path *relative to the upload root* — the worker
	// resolves it against the unzipped PDFs archive (if any). Empty when
	// the entry had no `file = {…}` field or the path could not be parsed.
	AttachmentPath string `json:"attachment_path,omitempty"`
	RawBibtex      string `json:"raw_bibtex,omitempty"` // preserved for round-trip
	SourceFormat   string `json:"source_format"`        // "bibtex" | "ris"
}

// FirstAuthorSurname returns the surname of the first listed author, used
// by the dedup matcher. Handles both "Last, First" and "First Last" forms.
func (e RefEntry) FirstAuthorSurname() string {
	if len(e.Authors) == 0 {
		return ""
	}
	return dedup.SurnameOf(e.Authors[0])
}

// AuthorsString joins authors with ", " for storage in documents.authors.
func (e RefEntry) AuthorsString() string {
	if len(e.Authors) == 0 {
		return ""
	}
	out := e.Authors[0]
	for _, a := range e.Authors[1:] {
		out += ", " + a
	}
	return out
}

// DuplicateMatch is one hit returned by the duplicate detector. Signal
// indicates *why* this match fired — the UI uses it to label the conflict
// ("matched on DOI" vs. "matched on title").
type DuplicateMatch struct {
	DocumentID  string  `json:"document_id"`
	Signal      string  `json:"signal"` // "doi" | "title_author" | "content_hash"
	Score       float64 `json:"score"`  // 0..1, higher = stronger match
	FileName    string  `json:"file_name"`
	Description string  `json:"description"`
	Authors     string  `json:"authors"`
	PubYear     string  `json:"pub_year,omitempty"`
	Venue       string  `json:"venue,omitempty"`
	DOI         string  `json:"doi,omitempty"`
}
