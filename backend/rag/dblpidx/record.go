package dblpidx

import (
	"strings"
	"unicode"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

// Record is one DBLP bibliography entry, as stored in the index.
//
// Search fills only the fields it selects (Key, Title, Authors, Year, Type);
// Lookup fills everything, with the crossref'd proceedings record already
// merged in.
type Record struct {
	Key     string
	Title   string
	Authors []string
	Editors []string
	Year    string

	// Type is the publication class, spelled the way the dblp.org search API
	// spells it ("Conference and Workshop Papers", …), because the match
	// filters in package rag test those strings.
	Type string

	// Entry is the BibTeX entry type ("inproceedings", "article", …).
	Entry string

	Journal   string
	Booktitle string
	Pages     string
	Volume    string
	Number    string
	Publisher string
	Series    string
	School    string
	ISBN      string
	DOI       string
	URL       string

	// Crossref is the key of the proceedings record this entry belongs to, for
	// inproceedings. Lookup resolves it and leaves it set for callers that want
	// to know where Booktitle came from.
	Crossref string
}

// authorSep joins multi-valued fields inside a single column. DBLP names never
// contain it.
const authorSep = "|"

func joinNames(names []string) string { return strings.Join(names, authorSep) }
func splitNames(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(s, authorSep)
}

// IndexKey folds a title into the form stored in records.title_norm and used
// for exact lookups: compatibility-normalized, accents removed, lowercased,
// every run of non-alphanumeric characters collapsed to a single space.
//
// This is the index's own normalization contract, deliberately independent of
// rag.NormalizeTitle — which stays the similarity-comparison normalization and
// keeps accents. The only invariant that matters here is that Build and Search
// call this same function, so changing it means bumping SchemaVersion.
func IndexKey(title string) string {
	var b strings.Builder
	b.Grow(len(title))
	lastSpace := true // suppresses a leading space
	for _, r := range strings.ToLower(fold(title)) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			lastSpace = false
		} else if !lastSpace {
			b.WriteByte(' ')
			lastSpace = true
		}
	}
	return strings.TrimSpace(b.String())
}

// ligatures are the letters Unicode normalization leaves alone because they
// are letters in their own right rather than a base plus a mark — so "ÆPIC"
// and the "AEPIC" a reader (or a PDF extractor) writes for it would otherwise
// never meet.
var ligatures = strings.NewReplacer(
	"æ", "ae", "Æ", "AE",
	"œ", "oe", "Œ", "OE",
	"ø", "o", "Ø", "O",
	"ß", "ss", "ẞ", "SS",
	"đ", "d", "Đ", "D",
	"ð", "d", "Ð", "D",
	"þ", "th", "Þ", "TH",
	"ł", "l", "Ł", "L",
	"ħ", "h", "Ħ", "H",
	"ŋ", "ng", "Ŋ", "NG",
	"ı", "i",
)

// fold applies compatibility normalization and removes diacritical marks, so
// that "Largouët" and "Largouet" reduce to the same index key — and so do the
// mathematical-italic letters a PDF extractor yields for a formula in a title
// ("𝑂(𝑛)") and the plain ones DBLP records ("O(n)").
func fold(s string) string {
	t := transform.Chain(norm.NFKD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)
	out, _, err := transform.String(t, ligatures.Replace(s))
	if err != nil {
		return s
	}
	return out
}

// dblpTypes maps a dblp.xml element name to the publication class the dblp.org
// search API reports for it, and to the BibTeX entry type DBLP emits.
//
// article is special-cased in classify: preprints (CoRR and anything marked
// publtype="informal") are reported as informal publications, which is what
// keeps rag's "prefer a formal publication over a preprint" rule working.
var dblpTypes = map[string]struct{ class, entry string }{
	"inproceedings": {"Conference and Workshop Papers", "inproceedings"},
	"article":       {"Journal Articles", "article"},
	"incollection":  {"Parts in Books or Collections", "incollection"},
	"book":          {"Books and Theses", "book"},
	"phdthesis":     {"Books and Theses", "phdthesis"},
	"mastersthesis": {"Books and Theses", "mastersthesis"},
	"proceedings":   {"Editorship", "proceedings"},
	"data":          {"Data and Artifacts", "misc"},
}

// classify returns the publication class and BibTeX entry type for a record.
// element is the dblp.xml element name, publtype its publtype attribute, and
// journal its <journal> value.
func classify(element, publtype, journal string) (class, entry string, ok bool) {
	t, ok := dblpTypes[element]
	if !ok {
		return "", "", false
	}
	class, entry = t.class, t.entry
	if element == "article" && isPreprint(publtype, journal) {
		class = "Informal and Other Publications"
	}
	return class, entry, true
}

// isPreprint reports whether a journal article is really a preprint. DBLP marks
// them with publtype="informal" (sometimes "informal withdrawn"); CoRR/arXiv
// entries are the bulk of them.
func isPreprint(publtype, journal string) bool {
	if strings.Contains(strings.ToLower(publtype), "informal") {
		return true
	}
	return strings.EqualFold(strings.TrimSpace(journal), "CoRR")
}
