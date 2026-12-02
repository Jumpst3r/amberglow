package rag

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// DocItem represents a single text item extracted from a PDF, including its
// page number and the section heading that was active when it appeared.
type DocItem struct {
	Text    string
	Page    int
	Heading string
	// NoMergePrev marks an item that is NOT adjacent to the previous
	// item in the page's text stream (a dropped caption/footnote/header
	// sat between them, or the reading-order sort moved them apart).
	// The chunker must not concatenate it onto the previous item: the
	// merged chunk would not be a contiguous substring of the page's
	// pdf.js text stream, so the frontend could not highlight it.
	NoMergePrev bool
}

// doiPattern matches standard DOI strings of the form 10.XXXX/suffix.
var doiPattern = regexp.MustCompile(`(?i)\b(10\.\d{4,9}/[-._;()/:A-Za-z0-9]+)`)

// ExtractDOIFromText scans text for the first DOI string and returns it,
// stripped of any trailing punctuation. Returns "" if none is found.
func ExtractDOIFromText(text string) string {
	m := doiPattern.FindString(text)
	if m == "" {
		return ""
	}
	return strings.TrimRight(m, ".,;)")
}

// sanitizeUTF8 replaces invalid UTF-8 sequences with the Unicode replacement character.
func sanitizeUTF8(s string) string {
	if utf8.ValidString(s) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size == 1 {
			b.WriteRune('�')
		} else {
			b.WriteRune(r)
		}
		i += size
	}
	return b.String()
}
