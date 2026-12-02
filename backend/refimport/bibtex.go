package refimport

import (
	"net/url"
	"regexp"
	"strings"

	"github.com/Jumpst3r/amberglow/backend/db"
)

// ParseBibtex splits a .bib document into individual @entry{…} blocks and
// returns one RefEntry per entry. Comments and @string/@preamble/@comment
// directives are ignored. The parser is brace-aware so values containing
// nested {…} (e.g. `title = {The {GAN} Zoo}`) round-trip correctly.
func ParseBibtex(raw string) []RefEntry {
	blocks := splitBibtexEntries(raw)
	out := make([]RefEntry, 0, len(blocks))
	for _, b := range blocks {
		entry, ok := parseBibtexEntry(b)
		if !ok {
			continue
		}
		out = append(out, entry)
	}
	return out
}

// splitBibtexEntries walks raw and returns the substring of every
// @entryType{…} block. It skips @comment, @preamble, and @string blocks
// since those carry no bibliographic data.
func splitBibtexEntries(raw string) []string {
	var out []string
	i := 0
	for i < len(raw) {
		// Find the next @
		at := strings.IndexByte(raw[i:], '@')
		if at < 0 {
			break
		}
		i += at
		// Read entry type (letters)
		j := i + 1
		for j < len(raw) && isAlpha(raw[j]) {
			j++
		}
		entryType := strings.ToLower(raw[i+1 : j])
		// Skip whitespace
		for j < len(raw) && (raw[j] == ' ' || raw[j] == '\t') {
			j++
		}
		if j >= len(raw) || raw[j] != '{' {
			i = j
			continue
		}
		// Brace-match to find the end of this block.
		depth := 0
		k := j
		for ; k < len(raw); k++ {
			switch raw[k] {
			case '{':
				depth++
			case '}':
				depth--
				if depth == 0 {
					k++
					goto endBlock
				}
			}
		}
	endBlock:
		block := raw[i:k]
		i = k
		switch entryType {
		case "comment", "preamble", "string":
			continue
		}
		out = append(out, block)
	}
	return out
}

var (
	bibtexHeaderRe = regexp.MustCompile(`(?s)^@(\w+)\s*\{\s*([^,]*),`)
)

func parseBibtexEntry(block string) (RefEntry, bool) {
	m := bibtexHeaderRe.FindStringSubmatch(block)
	if len(m) < 3 {
		return RefEntry{}, false
	}
	entryType := strings.ToLower(strings.TrimSpace(m[1]))
	citationKey := strings.TrimSpace(m[2])

	entry := RefEntry{
		CitationKey:  citationKey,
		RawBibtex:    block,
		SourceFormat: "bibtex",
	}

	switch entryType {
	case "article":
		entry.VenueType = "journal"
	case "inproceedings", "incollection", "conference":
		entry.VenueType = "conference"
	default:
		entry.VenueType = entryType
	}

	entry.Title = bibField(block, "title")
	entry.Year = bibField(block, "year")
	entry.Pages = bibField(block, "pages")
	entry.Volume = bibField(block, "volume")
	entry.Number = bibField(block, "number")
	entry.ItemType = db.ItemTypeFromBibTeX(entryType)
	// A report names its institution, a thesis its school, a manual or a
	// standard the organisation behind it, where a book names its publisher.
	entry.Publisher = firstNonEmpty(bibField(block, "publisher"), bibField(block, "institution"), bibField(block, "school"), bibField(block, "organization"))
	entry.AccessDate = bibField(block, "urldate")
	entry.DOI = strings.TrimPrefix(strings.TrimPrefix(bibField(block, "doi"), "https://doi.org/"), "http://doi.org/")
	entry.Abstract = bibField(block, "abstract")
	entry.URL = bibField(block, "url")

	if entry.VenueType == "journal" {
		entry.Venue = bibField(block, "journal")
	} else {
		v := bibField(block, "booktitle")
		if v == "" {
			v = bibField(block, "journal")
		}
		entry.Venue = v
	}

	if a := bibField(block, "author"); a != "" {
		entry.Authors = splitBibtexAuthors(a)
	} else if a := bibField(block, "editor"); a != "" {
		entry.Authors = splitBibtexAuthors(a)
	}

	if k := bibField(block, "keywords"); k != "" {
		entry.Tags = splitKeywords(k)
	} else if k := bibField(block, "mendeley-tags"); k != "" {
		entry.Tags = splitKeywords(k)
	}

	if eprint := bibField(block, "eprint"); eprint != "" {
		// arXiv eprint identifiers; archivePrefix=arXiv may be set explicitly
		// but we accept the common case (modern arXiv IDs are unambiguous).
		entry.ArxivID = eprint
	}

	if file := bibField(block, "file"); file != "" {
		entry.AttachmentPath = parseMendeleyFileField(file)
	}

	return entry, entry.Title != "" || entry.DOI != "" || len(entry.Authors) > 0
}

// bibField extracts a named field from a BibTeX block. It accepts both
// brace-quoted (`field = {value}`) and double-quoted (`field = "value"`)
// values, and is tolerant of nested braces inside the value. Returns ""
// when the field is absent.
func bibField(block, name string) string {
	pat := regexp.MustCompile(`(?im)(^|,)\s*` + regexp.QuoteMeta(name) + `\s*=\s*`)
	loc := pat.FindStringIndex(block)
	if loc == nil {
		return ""
	}
	i := loc[1]
	if i >= len(block) {
		return ""
	}
	switch block[i] {
	case '{':
		// brace-balanced read
		depth := 0
		j := i
		for ; j < len(block); j++ {
			switch block[j] {
			case '{':
				depth++
			case '}':
				depth--
				if depth == 0 {
					return cleanBibValue(block[i+1 : j])
				}
			}
		}
	case '"':
		// quote-balanced read; braces inside still escape the quote
		depth := 0
		j := i + 1
		for ; j < len(block); j++ {
			switch block[j] {
			case '{':
				depth++
			case '}':
				if depth > 0 {
					depth--
				}
			case '"':
				if depth == 0 {
					return cleanBibValue(block[i+1 : j])
				}
			}
		}
	default:
		// bare numeric / identifier value (e.g. year = 2023)
		j := i
		for j < len(block) && (isAlpha(block[j]) || isDigit(block[j])) {
			j++
		}
		return cleanBibValue(block[i:j])
	}
	return ""
}

// cleanBibValue collapses whitespace and strips LaTeX braces / common
// escapes. We do not attempt full LaTeX-to-Unicode conversion — the
// remaining ASCII approximations are acceptable for display and search.
func cleanBibValue(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	s = strings.ReplaceAll(s, "{", "")
	s = strings.ReplaceAll(s, "}", "")
	s = strings.ReplaceAll(s, "\\&", "&")
	s = strings.ReplaceAll(s, "\\_", "_")
	s = strings.ReplaceAll(s, "\\%", "%")
	s = strings.ReplaceAll(s, "\\$", "$")
	s = strings.ReplaceAll(s, "\\#", "#")
	s = strings.ReplaceAll(s, "\\", "")
	return strings.TrimSpace(s)
}

// splitBibtexAuthors splits a BibTeX author field on " and " (case-insensitive,
// not inside braces) into individual author display strings. Each author is
// normalised to "First Last" form.
func splitBibtexAuthors(s string) []string {
	// Tokenise around " and " at brace depth 0.
	var parts []string
	depth := 0
	start := 0
	low := strings.ToLower(s)
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '{':
			depth++
		case '}':
			if depth > 0 {
				depth--
			}
		}
		if depth == 0 && i+5 <= len(s) && low[i:i+5] == " and " {
			parts = append(parts, s[start:i])
			start = i + 5
			i += 4
		}
	}
	parts = append(parts, s[start:])

	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = cleanBibValue(p)
		if p == "" {
			continue
		}
		// Normalise "Last, First" → "First Last".
		if idx := strings.Index(p, ","); idx >= 0 {
			last := strings.TrimSpace(p[:idx])
			first := strings.TrimSpace(p[idx+1:])
			if first != "" {
				p = first + " " + last
			} else {
				p = last
			}
		}
		out = append(out, p)
	}
	return out
}

// splitKeywords splits a BibTeX keywords / mendeley-tags field on commas
// or semicolons.
func splitKeywords(s string) []string {
	s = cleanBibValue(s)
	fields := strings.FieldsFunc(s, func(r rune) bool {
		return r == ',' || r == ';'
	})
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		f = strings.TrimSpace(f)
		if f != "" {
			out = append(out, f)
		}
	}
	return out
}

// parseMendeleyFileField parses Mendeley's `file = {:/path:application/pdf;…}`
// syntax. The colon-separated triple format is `<label>:<path>:<mime>`,
// repeated and joined by ";". We pick the first PDF entry. Plain
// `file = {…}` (a path) is also accepted.
func parseMendeleyFileField(s string) string {
	candidates := strings.Split(s, ";")
	for _, c := range candidates {
		c = strings.TrimSpace(c)
		if c == "" {
			continue
		}
		// Mendeley triple form
		if parts := strings.Split(c, ":"); len(parts) >= 2 {
			path := parts[1]
			if path == "" && len(parts) >= 3 {
				path = parts[2]
			}
			if path != "" {
				return cleanFilePath(path)
			}
		}
		return cleanFilePath(c)
	}
	return ""
}

func cleanFilePath(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "file://")
	if u, err := url.PathUnescape(s); err == nil {
		s = u
	}
	return s
}

func isAlpha(b byte) bool { return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') }
func isDigit(b byte) bool { return b >= '0' && b <= '9' }
