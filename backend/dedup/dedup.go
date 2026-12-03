// Package dedup detects whether an incoming paper is already in a user's
// library, scoring three independent signals: exact DOI, exact PDF bytes, and
// a normalised title compared against the first author's surname.
//
// It is deliberately independent of any one ingestion path. Upload, URL
// import, the browser extension, the Zotero importer, the .bib/.ris importer
// and the MCP ingest tool all funnel through Find, so the same paper arriving
// by two different routes is recognised as the same paper.
package dedup

import (
	"strings"
	"unicode"

	"github.com/Jumpst3r/amberglow/backend/db"
)

// titleMatchFloor is the token-set similarity above which two titles are
// considered the same work. Tuned high: a false positive silently hides a
// paper the user asked for, which is worse than an occasional duplicate.
const titleMatchFloor = 0.92

// Signal names why a match fired. The import UI labels conflicts with it
// ("matched on DOI" reads very differently from "matched on title").
const (
	SignalDOI         = "doi"
	SignalContentHash = "content_hash"
	SignalTitleAuthor = "title_author"
)

// Candidate is an incoming paper described by whatever the calling ingestion
// path happens to know. Every field is optional: a path that only has the PDF
// bytes still gets content-hash matching, and one that only has bibliographic
// metadata still gets DOI and title matching.
type Candidate struct {
	DOI         string
	Title       string
	Authors     []string
	ContentHash string
	// ExcludeID suppresses one document from the results. Callers that check a
	// document already in the library against its neighbours set it to that
	// document's own ID, so it does not match itself.
	ExcludeID string
}

// Match is one hit from the detector.
type Match struct {
	DocumentID  string  `json:"document_id"`
	Signal      string  `json:"signal"`
	Score       float64 `json:"score"` // 0..1, higher = stronger match
	FileName    string  `json:"file_name"`
	Description string  `json:"description"`
	Authors     string  `json:"authors"`
	PubYear     string  `json:"pub_year,omitempty"`
	Venue       string  `json:"venue,omitempty"`
	DOI         string  `json:"doi,omitempty"`
}

// FirstAuthorSurname returns the surname of the first listed author.
func (c Candidate) FirstAuthorSurname() string {
	if len(c.Authors) == 0 {
		return ""
	}
	return SurnameOf(c.Authors[0])
}

// Find returns every existing document that plausibly matches the candidate,
// strongest signal per document. An empty result means the paper is new to
// this user's library.
//
// Signals are aggregated per document, so a paper matched by both DOI and
// title yields one entry carrying the stronger of the two.
func Find(c Candidate, userID string) ([]Match, error) {
	hits := map[string]Match{}
	upsert := func(m Match) {
		if m.DocumentID == c.ExcludeID {
			return
		}
		if existing, ok := hits[m.DocumentID]; !ok || m.Score > existing.Score {
			hits[m.DocumentID] = m
		}
	}

	// 1. DOI exact match (case-insensitive). Strongest signal.
	if doi := strings.TrimSpace(c.DOI); doi != "" {
		docs, err := db.FindDocumentsByDOIAndUser(doi, userID)
		if err != nil {
			return nil, err
		}
		for _, d := range docs {
			upsert(matchFromDoc(d, SignalDOI, 1.0))
		}
	}

	// 2. Content hash on the attached PDF. Exact-bytes match.
	if c.ContentHash != "" {
		doc, err := db.FindDocumentByHashAndUser(c.ContentHash, userID)
		if err != nil {
			return nil, err
		}
		if doc != nil {
			upsert(Match{
				DocumentID:  doc.ID,
				Signal:      SignalContentHash,
				Score:       1.0,
				FileName:    doc.FileName,
				Description: doc.FileName, // FindDocumentByHashAndUser returns slim
			})
		}
	}

	// 3. Title + first-author fuzzy match. Bail out on titles too short to be
	// meaningful, which would otherwise match on stop words alone.
	normTitle := NormaliseTitle(c.Title)
	firstAuthor := normaliseSurname(c.FirstAuthorSurname())
	if len(normTitle) >= 12 {
		all, err := db.ListDocumentsForTitleMatch(userID)
		if err != nil {
			return nil, err
		}
		for _, d := range all {
			score := TitleSimilarity(normTitle, NormaliseTitle(d.Description))
			if score < titleMatchFloor {
				continue
			}
			// Reject when both sides name an author and they share no surname.
			// A document with no author info is still accepted, at lower
			// confidence, because the title agreement carries the match.
			if firstAuthor != "" && d.Authors != "" && !surnameOverlap(firstAuthor, d.Authors) {
				continue
			}
			upsert(matchFromDoc(d, SignalTitleAuthor, score))
		}
	}

	out := make([]Match, 0, len(hits))
	for _, m := range hits {
		out = append(out, m)
	}
	return out, nil
}

// IsDuplicate reports whether the candidate matches anything already in the
// user's library. It is the yes/no form used by ingestion paths that surface a
// simple "already in your library" notice rather than a resolution wizard.
func IsDuplicate(c Candidate, userID string) (bool, *Match, error) {
	matches, err := Find(c, userID)
	if err != nil || len(matches) == 0 {
		return false, nil, err
	}
	best := matches[0]
	for _, m := range matches[1:] {
		if m.Score > best.Score {
			best = m
		}
	}
	return true, &best, nil
}

func matchFromDoc(d db.DocSlim, signal string, score float64) Match {
	return Match{
		DocumentID:  d.ID,
		Signal:      signal,
		Score:       score,
		FileName:    d.FileName,
		Description: d.Description,
		Authors:     d.Authors,
		PubYear:     d.PubYear,
		Venue:       d.Venue,
		DOI:         d.DOI,
	}
}

// ── Normalisation and scoring ─────────────────────────────────

// NormaliseTitle lower-cases and collapses everything that is not a letter or
// digit to single spaces, so "A Survey of Foo!" and "a survey of foo" compare
// equal.
func NormaliseTitle(s string) string {
	var b strings.Builder
	prevSpace := true
	for _, r := range strings.ToLower(s) {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
			prevSpace = false
		default:
			if !prevSpace {
				b.WriteRune(' ')
				prevSpace = true
			}
		}
	}
	return strings.TrimSpace(b.String())
}

func normaliseSurname(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// surnameOverlap reports whether the incoming surname appears as a token in
// the existing authors string, after normalising case and punctuation.
func surnameOverlap(incoming, existing string) bool {
	if incoming == "" {
		return false
	}
	for _, tok := range strings.Fields(NormaliseTitle(existing)) {
		if tok == incoming {
			return true
		}
	}
	return false
}

// TitleSimilarity scores two normalised titles in [0,1] by token-set Jaccard —
// the proportion of distinct tokens they share. This is robust to punctuation
// differences and minor word reordering without a Levenshtein dependency.
func TitleSimilarity(a, b string) float64 {
	if a == b && a != "" {
		return 1.0
	}
	tokA, tokB := uniqueTokens(a), uniqueTokens(b)
	if len(tokA) == 0 || len(tokB) == 0 {
		return 0
	}
	intersect := 0
	for t := range tokA {
		if tokB[t] {
			intersect++
		}
	}
	union := len(tokA) + len(tokB) - intersect
	if union == 0 {
		return 0
	}
	return float64(intersect) / float64(union)
}

func uniqueTokens(s string) map[string]bool {
	out := make(map[string]bool)
	for _, t := range strings.Fields(s) {
		if len(t) <= 2 {
			continue // skip stop-word-ish short tokens ("a", "of", "to")
		}
		out[t] = true
	}
	return out
}

// SurnameOf extracts a best-effort surname from a free-form author string,
// handling both "Last, First" and "First Last".
func SurnameOf(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if idx := strings.Index(s, ","); idx >= 0 {
		return strings.TrimSpace(s[:idx])
	}
	parts := strings.Fields(s)
	return parts[len(parts)-1]
}

// SplitAuthors turns the delimiter-separated author strings the non-BibTeX
// ingestion paths produce ("A; B", "A and B") into a slice.
func SplitAuthors(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	fields := strings.FieldsFunc(raw, func(r rune) bool { return r == ';' })
	if len(fields) == 1 {
		// No semicolons — try BibTeX's " and " separator instead.
		fields = strings.Split(raw, " and ")
	}
	var out []string
	for _, f := range fields {
		if f = strings.TrimSpace(f); f != "" {
			out = append(out, f)
		}
	}
	return out
}
