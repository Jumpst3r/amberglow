package refimport

import (
	"bufio"
	"strings"

	"github.com/Jumpst3r/amberglow/backend/db"
)

// ParseRIS parses a RIS-format reference list. RIS is line-oriented:
// each line starts with a 2-letter tag, followed by "  - " and the value.
// `TY` opens an entry, `ER` closes it. Multi-valued tags (AU, KW) are
// accumulated. Continuation lines (indented with no tag) append to the
// previous value.
//
// Reference: https://en.wikipedia.org/wiki/RIS_(file_format)
func ParseRIS(raw string) []RefEntry {
	var out []RefEntry
	var cur *RefEntry
	var lastTag string

	sc := bufio.NewScanner(strings.NewReader(raw))
	// Allow long abstract lines.
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)

	flush := func() {
		if cur != nil {
			cur.SourceFormat = "ris"
			out = append(out, *cur)
			cur = nil
			lastTag = ""
		}
	}

	for sc.Scan() {
		line := sc.Text()
		// RIS tag line: `XX  - value` where XX is two letters/digits.
		if len(line) >= 6 && line[2] == ' ' && line[3] == ' ' && line[4] == '-' {
			tag := line[:2]
			val := strings.TrimSpace(line[5:])
			lastTag = tag
			switch tag {
			case "TY":
				flush()
				cur = &RefEntry{}
				cur.VenueType = risTypeToVenueType(val)
				cur.ItemType = db.ItemTypeFromRIS(val)
			case "ER":
				flush()
			default:
				if cur == nil {
					continue
				}
				applyRISField(cur, tag, val)
			}
			continue
		}
		// Continuation line: append to last text-ish field on cur.
		if cur != nil && lastTag != "" {
			text := strings.TrimSpace(line)
			if text == "" {
				continue
			}
			appendRISContinuation(cur, lastTag, text)
		}
	}
	flush()
	return out
}

func applyRISField(e *RefEntry, tag, val string) {
	switch tag {
	case "TI", "T1", "CT":
		if e.Title == "" {
			e.Title = val
		}
	case "AU", "A1", "A2", "A3", "A4":
		e.Authors = append(e.Authors, normaliseAuthor(val))
	case "PY", "Y1":
		if e.Year == "" {
			e.Year = extractYear(val)
		}
	case "Y2":
		// The day a web page was read, as the app's own RIS writes it
		// ("2026/11/30/").
		e.AccessDate = strings.TrimRight(val, "/")
	case "DA":
		if e.Year == "" {
			e.Year = extractYear(val)
		}
	case "AB", "N2":
		if e.Abstract == "" {
			e.Abstract = val
		} else {
			e.Abstract += " " + val
		}
	case "JO", "JF", "JA", "T2", "BT":
		if e.Venue == "" {
			e.Venue = val
		}
	case "PB":
		e.Publisher = val
	case "VL":
		e.Volume = val
	case "IS":
		e.Number = val
	case "SP":
		e.Pages = val
	case "EP":
		if e.Pages != "" && !strings.Contains(e.Pages, "-") {
			e.Pages = e.Pages + "-" + val
		}
	case "DO":
		e.DOI = strings.TrimPrefix(strings.TrimPrefix(val, "https://doi.org/"), "http://doi.org/")
	case "UR":
		if e.URL == "" {
			e.URL = val
		}
	case "KW":
		e.Tags = append(e.Tags, val)
	case "L1", "L2", "UR_PDF":
		if e.AttachmentPath == "" {
			e.AttachmentPath = cleanFilePath(val)
		}
	}
}

func appendRISContinuation(e *RefEntry, tag, val string) {
	switch tag {
	case "AB", "N2":
		if e.Abstract == "" {
			e.Abstract = val
		} else {
			e.Abstract += " " + val
		}
	case "TI", "T1", "CT":
		if e.Title != "" {
			e.Title += " " + val
		}
	}
}

func risTypeToVenueType(t string) string {
	switch strings.ToUpper(strings.TrimSpace(t)) {
	case "JOUR":
		return "journal"
	case "CONF", "CPAPER":
		return "conference"
	case "BOOK":
		return "book"
	case "CHAP":
		return "chapter"
	case "THES":
		return "thesis"
	case "RPRT":
		return "report"
	}
	return strings.ToLower(strings.TrimSpace(t))
}

func extractYear(s string) string {
	// PY values look like "2023", "2023/05", or "2023///Spring".
	s = strings.TrimSpace(s)
	for i := 0; i+4 <= len(s); i++ {
		if isDigit(s[i]) && isDigit(s[i+1]) && isDigit(s[i+2]) && isDigit(s[i+3]) {
			return s[i : i+4]
		}
	}
	return ""
}

// normaliseAuthor converts "Last, First M." → "First M. Last".
func normaliseAuthor(s string) string {
	s = strings.TrimSpace(s)
	if idx := strings.Index(s, ","); idx >= 0 {
		last := strings.TrimSpace(s[:idx])
		first := strings.TrimSpace(s[idx+1:])
		if first != "" {
			return first + " " + last
		}
		return last
	}
	return s
}
