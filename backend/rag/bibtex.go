package rag

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/rag/dblpidx"
)

// validDblpRec matches expected DBLP record key formats (e.g. "journals/tbd/WangYBH24", "conf/uss/ConstableBCXXAK23").
var validDblpRec = regexp.MustCompile(`^[a-zA-Z0-9/_.-]+$`)

// LookupDblpBibtex renders the BibTeX entry for a DBLP record key from the
// local index and parses it.
//
// The entry is generated rather than downloaded, in DBLP's own condensed
// format, so what lands in documents.raw_bibtex stays interchangeable with the
// entries stored back when the .bib endpoint was fetched over the network.
//
// The record itself is returned alongside, because it carries the one thing the
// rendered entry throws away: an exact, pre-split author and editor list. Every
// caller that stores the entry also stores those names, rather than re-parsing
// them back out of the string we just built.
func LookupDblpBibtex(dblpRec string) (*db.BibtexMeta, string, *dblpidx.Record, error) {
	if !validDblpRec.MatchString(dblpRec) {
		return nil, "", nil, fmt.Errorf("invalid dblp record key: %q", dblpRec)
	}

	ix, err := dblpIndex()
	if err != nil {
		return nil, "", nil, err
	}
	rec, err := ix.Lookup(dblpRec)
	if err != nil {
		// A key stored months ago can be absent from a newer dump because the
		// record was merged or withdrawn upstream, not because the index is
		// broken.
		return nil, "", nil, err
	}

	raw := dblpidx.Bibtex(rec)
	meta := ParseBibtex(raw)
	meta.BibtexURL = dblpidx.BibURL(dblpRec)
	return meta, raw, rec, nil
}

// DblpCreators turns a DBLP record's author and editor lists into creator rows.
//
// DBLP writes names as "Given Family" and appends a numeric disambiguator to
// names it shares between people ("Wei Wang 0001"); both are dealt with here, so
// what reaches the table is the name as it is printed on the paper.
func DblpCreators(rec *dblpidx.Record) []db.Creator {
	if rec == nil {
		return nil
	}
	var out []db.Creator
	add := func(names []string, role string) {
		for i, n := range names {
			given, family := db.SplitPersonalName(dblpidx.Undisambiguate(n))
			if given == "" && family == "" {
				continue
			}
			out = append(out, db.Creator{
				Position: i,
				Role:     role,
				Given:    given,
				Family:   family,
				Source:   db.CreatorSourceDblp,
			})
		}
	}
	add(rec.Authors, db.RoleAuthor)
	add(rec.Editors, db.RoleEditor)
	return out
}

// ParseBibtex parses a raw bibtex entry string and extracts metadata.
func ParseBibtex(raw string) *db.BibtexMeta {
	m := &db.BibtexMeta{}

	// Determine entry type (article = journal, inproceedings = conference)
	typeRe := regexp.MustCompile(`(?i)^@(\w+)\{`)
	if match := typeRe.FindStringSubmatch(raw); len(match) > 1 {
		entryType := strings.ToLower(match[1])
		switch entryType {
		case "article":
			m.VenueType = "journal"
		case "inproceedings", "incollection":
			m.VenueType = "conference"
		default:
			m.VenueType = entryType
		}
	}

	m.Title = extractBibtexField(raw, "title")
	m.PubYear = extractBibtexField(raw, "year")
	m.Pages = extractBibtexField(raw, "pages")
	m.Volume = extractBibtexField(raw, "volume")
	m.Number = extractBibtexField(raw, "number")
	m.Publisher = extractBibtexField(raw, "publisher")
	m.DOI = extractBibtexField(raw, "doi")

	// Venue: journal field for articles, booktitle for conference papers
	if m.VenueType == "journal" {
		m.Venue = extractBibtexField(raw, "journal")
	} else {
		m.Venue = extractBibtexField(raw, "booktitle")
	}

	return m
}

// extractBibtexField extracts a single field value from a bibtex entry.
// Handles nested braces correctly (e.g. journal = {{IEEE} Trans. Big Data}).
func extractBibtexField(raw, field string) string {
	// Find the field assignment: field = {
	pattern := regexp.MustCompile(`(?im)^\s*` + regexp.QuoteMeta(field) + `\s*=\s*\{`)
	loc := pattern.FindStringIndex(raw)
	if loc == nil {
		return ""
	}

	// Find the matching closing brace, accounting for nesting
	start := loc[1] - 1 // position of the opening {
	depth := 0
	end := -1
	for i := start; i < len(raw); i++ {
		switch raw[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				end = i
				break
			}
		}
		if end >= 0 {
			break
		}
	}
	if end < 0 {
		return ""
	}

	val := raw[start+1 : end]
	// Clean up multiline values
	val = strings.Join(strings.Fields(val), " ")
	// Remove latex braces
	val = strings.ReplaceAll(val, "{", "")
	val = strings.ReplaceAll(val, "}", "")
	// Remove LaTeX backslash escapes (e.g. \_ → _, \& → &)
	val = strings.ReplaceAll(val, "\\", "")
	return strings.TrimSpace(val)
}

// bibtexHeader matches the opening line of a BibTeX entry, capturing the entry
// type and the cite key.
var bibtexHeader = regexp.MustCompile(`(?s)^\s*@(\w+)\s*\{\s*([^,]*),`)

// IsPlaceholderBibtex reports whether a stored entry is a @misc one.
//
// @misc is what a .bib import falls back to for an entry it could not type,
// and what this app exports for a paper that never matched anything upstream:
// a placeholder that says nothing about what the work is. A DBLP record for
// the same paper supersedes it. Every other entry type is a real claim and is
// left alone. db's missingMetadataWhere applies the same rule in SQL.
func IsPlaceholderBibtex(raw string) bool {
	m := bibtexHeader.FindStringSubmatch(raw)
	return m != nil && strings.EqualFold(m[1], "misc")
}

// citeKey returns the cite key of a stored BibTeX entry, or "".
func citeKey(raw string) string {
	m := bibtexHeader.FindStringSubmatch(raw)
	if m == nil {
		return ""
	}
	return strings.TrimSpace(m[2])
}

// withCiteKey rewrites a rendered entry's header to carry the given cite key,
// leaving its entry type and every field alone.
func withCiteKey(raw, key string) string {
	loc := bibtexHeader.FindStringSubmatchIndex(raw)
	if loc == nil || key == "" {
		return raw
	}
	return raw[:loc[4]] + key + raw[loc[5]:]
}

// StoreDblpBibtexMeta looks up the bibtex for a document and stores both the
// parsed metadata and the raw bibtex string. Returns true if successful.
func StoreDblpBibtexMeta(docID, dblpRec string) bool {
	return storeDblpBibtexMeta(docID, dblpRec, "")
}

// StoreDblpBibtexMetaKeepingKey is StoreDblpBibtexMeta for a document that
// already carries a placeholder entry. The DBLP record replaces it, but the
// placeholder's cite key is carried over onto the new entry.
//
// The cite key is the one part of a stored entry that is not a claim about the
// work: it is the name a user's existing LaTeX refers to the paper by. Writing
// DBLP's own key over an imported one would upgrade the metadata and silently
// break every \cite that names it — which is the case bibgen preserves the
// cached key for in the first place. An entry with no readable key falls back
// to DBLP's.
func StoreDblpBibtexMetaKeepingKey(docID, dblpRec, existingEntry string) bool {
	return storeDblpBibtexMeta(docID, dblpRec, citeKey(existingEntry))
}

func storeDblpBibtexMeta(docID, dblpRec, keepKey string) bool {
	if dblpRec == "" {
		return false
	}
	meta, raw, rec, err := LookupDblpBibtex(dblpRec)
	if err != nil {
		logging.Errorf("[bibtex] lookup error for %s: %v", dblpRec, err)
		return false
	}
	if keepKey != "" {
		raw = withCiteKey(raw, keepKey)
		logging.Infof("[bibtex] doc %s: kept cite key %q over the %s entry", docID, keepKey, dblpRec)
	}
	if err := db.SetDocumentBibtexMeta(docID, *meta, raw); err != nil {
		logging.Errorf("[bibtex] store error for doc %s: %v", docID, err)
		return false
	}
	// The record's own author and editor lists replace whatever the heuristic
	// parse left behind — except where a person has corrected the names by hand,
	// which ReplaceCreatorsFromSource leaves alone.
	if creators := DblpCreators(rec); len(creators) > 0 {
		if wrote, err := db.ReplaceCreatorsFromSource(docID, creators, db.CreatorSourceDblp); err != nil {
			logging.Errorf("[bibtex] store creators for doc %s: %v", docID, err)
		} else if wrote {
			logging.Infof("[bibtex] doc %s: stored %d creators from %s", docID, len(creators), dblpRec)
		}
	}
	if meta.Title != "" {
		if err := db.UpdateDocumentFields(docID, map[string]string{"description": meta.Title}); err != nil {
			logging.Errorf("[bibtex] update title for doc %s: %v", docID, err)
		} else {
			logging.Infof("[bibtex] updated title for doc %s: %q", docID, meta.Title)
		}
	}
	return true
}
