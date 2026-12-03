package rag

import (
	"regexp"
	"strings"
)

// workSignals are what the leading pages show about the kind of work by
// pattern alone, without the model: identifiers that only one kind of work
// carries in its header. They confirm or correct the model's answer (see
// applySignals).
type workSignals struct {
	// Standard is a standards body's number printed in the page-1 header
	// ("RFC 9110", "ISO/IEC 27001:2022", "IEEE Std 802.11-2020"), with the
	// body that issues it.
	Standard          string
	StandardPublisher string
	// ISBN is a checksum-valid ISBN printed on one of the pages, normalised to
	// its digits (and X).
	ISBN string
	// ArXivID is an arXiv identifier stamped on page 1 ("2301.01234").
	ArXivID string
}

// headerLines is how many non-empty lines from the top of page 1 count as its
// header: where a standard prints its number. A paper that cites a standard
// in its abstract is past this.
const headerLines = 20

var (
	rfcHeader  = regexp.MustCompile(`(?im)^\s*Request\s+for\s+Comments:\s*(\d{1,5})\b`)
	isoNumber  = regexp.MustCompile(`\b(ISO(?:/IEC)?(?:/IEEE)?(?:/ASTM)?\s+\d{3,5}(?:-\d{1,3})*(?::\d{4})?)\b`)
	iecNumber  = regexp.MustCompile(`\b(IEC\s+\d{4,5}(?:-\d{1,3})*(?::\d{4})?)\b`)
	ieeeNumber = regexp.MustCompile(`\b(IEEE\s+Std\.?\s+\d{3,5}(?:\.\d+)*[a-z]{0,2}(?:-\d{4})?)`)
	gppNumber  = regexp.MustCompile(`\b(3GPP\s+T[SR]\s+\d{2}\.\d{3})\b`)
	etsiNumber = regexp.MustCompile(`\b(ETSI\s+(?:EN|TS|TR|ES|EG|GS|GR)\s+\d{3}\s?\d{3}(?:-\d{1,2})*)\b`)
	ituNumber  = regexp.MustCompile(`\b(ITU-T\s+(?:Recommendation\s+)?[A-Z]\.\d{1,4}(?:\.\d+)?)\b`)
	fipsNumber = regexp.MustCompile(`\b(FIPS\s+(?:PUB\s+)?\d{2,3}(?:-\d)?)\b`)

	isbnPattern  = regexp.MustCompile(`(?i)\bISBN(?:-1[03])?[:\s]*((?:97[89][\s-]?)?(?:\d[\s-]?){9}[\dX])\b`)
	arxivPattern = regexp.MustCompile(`(?i)\barXiv:\s*(\d{4}\.\d{4,5})(?:v\d+)?\b`)
	spaceRuns    = regexp.MustCompile(`\s+`)
)

// detectSignals reads the patterns out of the leading pages (Pages[0] is page
// 1) and, for an ISBN, the last page.
func detectSignals(text docText) workSignals {
	var s workSignals
	pages := text.Pages
	if len(pages) == 0 {
		return s
	}
	header := pageHeader(pages[0], headerLines)

	if m := rfcHeader.FindStringSubmatch(header); m != nil {
		s.Standard, s.StandardPublisher = "RFC "+m[1], "IETF"
	} else {
		for _, p := range []struct {
			re        *regexp.Regexp
			publisher string
		}{
			{isoNumber, "ISO"},
			{ieeeNumber, "IEEE"},
			{gppNumber, "3GPP"},
			{etsiNumber, "ETSI"},
			{iecNumber, "IEC"},
			{ituNumber, "ITU-T"},
			{fipsNumber, "NIST"},
		} {
			// A cover often prints the number twice, split over lines and
			// then in full ("ISO/IEC 27001:2022(E)"); the longest is kept.
			best := ""
			for _, m := range p.re.FindAllStringSubmatch(header, -1) {
				if n := spaceRuns.ReplaceAllString(m[1], " "); len(n) > len(best) {
					best = n
				}
			}
			if best != "" {
				s.Standard, s.StandardPublisher = best, p.publisher
				break
			}
		}
	}

	for _, page := range append(append([]string{}, pages...), text.Last) {
		for _, m := range isbnPattern.FindAllStringSubmatch(page, -1) {
			if isbn := normalizeISBN(m[1]); isbn != "" {
				s.ISBN = isbn
				break
			}
		}
		if s.ISBN != "" {
			break
		}
	}

	if m := arxivPattern.FindStringSubmatch(pages[0]); m != nil {
		s.ArXivID = m[1]
	}
	return s
}

// pageHeader is the first n non-empty lines of a page.
func pageHeader(page string, n int) string {
	var out []string
	for _, line := range strings.Split(page, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		out = append(out, line)
		if len(out) == n {
			break
		}
	}
	return strings.Join(out, "\n")
}

// normalizeISBN returns an ISBN-10 or ISBN-13 as its bare digits when its
// check digit is right, else "".
func normalizeISBN(s string) string {
	var b strings.Builder
	for _, r := range strings.ToUpper(s) {
		if r >= '0' && r <= '9' || r == 'X' {
			b.WriteRune(r)
		}
	}
	d := b.String()
	switch len(d) {
	case 10:
		sum := 0
		for i, r := range d {
			v := int(r - '0')
			if r == 'X' {
				if i != 9 {
					return ""
				}
				v = 10
			}
			sum += v * (10 - i)
		}
		if sum%11 == 0 {
			return d
		}
	case 13:
		if strings.ContainsRune(d, 'X') {
			return ""
		}
		sum := 0
		for i, r := range d {
			v := int(r - '0')
			if i%2 == 1 {
				v *= 3
			}
			sum += v
		}
		if sum%10 == 0 {
			return d
		}
	}
	return ""
}

// applySignals corrects the model's answer where the pages' identifiers say
// otherwise. A signal only overrides a vague answer (no type, "document", a
// "report" or "manuscript" where the header names a standard); a specific
// answer the signal does not contradict stands. It fills the number and
// publisher a standard's header gives when the model left them empty.
func (m *InferredMetadata) applySignals(s workSignals) {
	vague := func(types ...string) bool {
		if m.ItemType == "" || m.ItemType == unknownItemType || m.ItemType == "document" {
			return true
		}
		for _, t := range types {
			if m.ItemType == t {
				return true
			}
		}
		return false
	}

	if s.Standard != "" && vague("report", "manuscript") {
		m.ItemType = "standard"
	}
	if m.ItemType == "standard" && s.Standard != "" {
		if strings.TrimSpace(m.Number) == "" {
			m.Number = s.Standard
		}
		if strings.TrimSpace(m.Publisher) == "" {
			m.Publisher = s.StandardPublisher
		}
	}

	if s.ISBN != "" {
		if vague() {
			m.ItemType = "book"
		}
		m.ISBN = s.ISBN
	}

	if s.ArXivID != "" && vague("manuscript") {
		m.ItemType = "preprint"
	}
}
