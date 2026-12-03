package dblpidx

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
)

// BibSource is the provenance line DBLP puts on every entry it emits.
const BibSource = "dblp computer science bibliography, https://dblp.org"

// BibURL returns the canonical dblp.org URL for a record's BibTeX entry. It is
// stored as documents.bibtex_url and rendered as a link in the UI; nothing
// fetches it.
func BibURL(key string) string {
	return "https://dblp.org/rec/" + key + ".bib"

}

// Bibtex renders a record as a BibTeX entry in DBLP's condensed format: the
// same field set, order and layout dblp.org/rec/<key>.bib serves, so entries
// built here are interchangeable with the ones already stored in
// documents.raw_bibtex.
//
// One deliberate difference: accented characters stay as UTF-8 rather than
// being escaped into LaTeX macros (Largouët, not Largou{\"{e}}t). Every modern
// TeX pipeline reads UTF-8, and the entries this app stores from Crossref are
// UTF-8 already.
func Bibtex(rec *Record) string {
	var b strings.Builder
	fmt.Fprintf(&b, "@%s{DBLP:%s,\n", rec.Entry, rec.Key)

	field := func(name, value string) {
		if value == "" {
			return
		}
		fmt.Fprintf(&b, "  %-12s = {%s},\n", name, value)
	}
	names := func(name string, list []string) {
		if len(list) == 0 {
			return
		}
		protected := make([]string, len(list))
		for i, n := range list {
			protected[i] = protectName(Undisambiguate(n))
		}
		// Continuation lines align under the opening brace, 18 columns in.
		field(name, strings.Join(protected, " and\n"+strings.Repeat(" ", 18)))
	}

	names("author", rec.Authors)
	names("editor", rec.Editors)
	field("title", protectAcronyms(rec.Title))
	if rec.Entry == "article" {
		field("journal", protectAcronyms(rec.Journal))
	} else {
		field("booktitle", protectAcronyms(rec.Booktitle))
	}
	field("series", protectAcronyms(rec.Series))
	field("volume", rec.Volume)
	field("number", rec.Number)
	field("pages", pageRange(rec.Pages))
	field("publisher", protectAcronyms(rec.Publisher))
	field("school", protectAcronyms(rec.School))
	field("year", rec.Year)
	field("isbn", rec.ISBN)
	field("url", rec.URL)
	field("doi", rec.DOI)
	field("biburl", BibURL(rec.Key))

	// bibsource closes the entry, so it carries no trailing comma.
	fmt.Fprintf(&b, "  %-12s = {%s}\n}", "bibsource", BibSource)
	return b.String()
}

// pageRange renders a page range the way BibTeX wants it: an en-dash range
// written as "--". DBLP's XML stores "1067-1075" and its BibTeX output
// "1067--1075". Hyphens that are already doubled are left alone.
func pageRange(pages string) string {
	if pages == "" {
		return ""
	}
	var b strings.Builder
	for i := 0; i < len(pages); i++ {
		if pages[i] != '-' {
			b.WriteByte(pages[i])
			continue
		}
		run := 0
		for i+run < len(pages) && pages[i+run] == '-' {
			run++
		}
		if run == 1 {
			b.WriteString("--")
		} else {
			b.WriteString(pages[i : i+run])
		}
		i += run - 1
	}
	return b.String()
}

// Undisambiguate drops the numeric suffix DBLP appends to tell same-named
// authors apart ("Kun He 0001"). It identifies a person in the bibliography,
// not in a citation: DBLP leaves it out of the BibTeX it serves, and a caller
// comparing an author list against the one on a PDF will not find it there
// either.
func Undisambiguate(name string) string {
	parts := strings.Fields(name)
	if len(parts) < 2 {
		return name
	}
	if _, err := strconv.Atoi(parts[len(parts)-1]); err != nil {
		return name
	}
	return strings.Join(parts[:len(parts)-1], " ")
}

// protectName brace-protects the hyphens in a compound given name
// ("Pierre{-}Alain Fouque"), as DBLP does, so BibTeX's name parser does not
// treat the halves as separate initials when it abbreviates.
func protectName(name string) string {
	return strings.ReplaceAll(name, "-", "{-}")
}

// protectAcronyms wraps all-caps words in braces — {IEEE}, {ACM}, {SIGKDD} —
// which is how DBLP stops BibTeX styles that lowercase titles from mangling
// them. Trailing punctuation stays outside the braces.
func protectAcronyms(s string) string {
	if s == "" {
		return ""
	}
	words := strings.Split(s, " ")
	for i, w := range words {
		core := strings.TrimRight(w, ".,;:?!)")
		suffix := w[len(core):]
		prefix := ""
		if rest := strings.TrimLeft(core, "("); rest != core {
			prefix, core = core[:len(core)-len(rest)], rest
		}
		if isAcronym(core) {
			words[i] = prefix + "{" + core + "}" + suffix
		}
	}
	return strings.Join(words, " ")
}

// minAcronym is the shortest word protectAcronyms braces. DBLP's own rule is
// not published; three is the threshold that reproduces its output on the
// cases that matter ({ACM}, {IEEE}, {SIGKDD}) while leaving alone the
// two-letter state and province codes that fill proceedings titles ("Halifax,
// NS, Canada"), which DBLP does not brace.
const minAcronym = 3

// isAcronym reports whether a word reads as an acronym: enough uppercase
// letters, and nothing but uppercase letters and digits.
func isAcronym(w string) bool {
	upper := 0
	for _, r := range w {
		switch {
		case unicode.IsUpper(r):
			upper++
		case unicode.IsDigit(r):
		default:
			return false
		}
	}
	return upper >= minAcronym
}
