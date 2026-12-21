package rag

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/Jumpst3r/amberglow/backend/bibgen"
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
	// StampYears are the years in a publisher's download stamp on any of the
	// leading pages ("Downloaded on December 10,2026 at 10:04:33 UTC from
	// IEEE Xplore", "This content downloaded from … on Thu, 10 Dec 2026"):
	// the day a copy was fetched, never when the work was published.
	StampYears map[int]bool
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

	// downloadStamp is the rest of a line after "downloaded" (or "accessed
	// on"), where publishers print when the copy was fetched.
	downloadStamp = regexp.MustCompile(`(?i)\b(?:downloaded|accessed\s+on)\b[^\n]{0,160}`)
	stampYear     = regexp.MustCompile(`\b(19[5-9]\d|20\d\d)\b`)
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
	s.StampYears = downloadStampYears(pages)
	return s
}

// downloadStampYears collects the years printed in download stamps on the
// pages. Addresses and DOIs in the stamp ("Downloaded from
// https://…/doi/10.1111/j.1365-2486.2009.02052.x") are skipped: a year inside
// one is the work's own.
func downloadStampYears(pages []string) map[int]bool {
	var out map[int]bool
	for _, page := range pages {
		for _, span := range downloadStamp.FindAllString(page, -1) {
			for _, word := range strings.Fields(span) {
				lw := strings.ToLower(word)
				if strings.Contains(lw, "://") || strings.Contains(lw, "doi") || strings.Contains(lw, "@") ||
					strings.HasPrefix(strings.TrimLeft(lw, "([<"), "10.") {
					continue
				}
				for _, y := range stampYear.FindAllString(word, -1) {
					if out == nil {
						out = map[int]bool{}
					}
					n, _ := strconv.Atoi(y)
					out[n] = true
				}
			}
		}
	}
	return out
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

	// A date in the year the copy was downloaded is the stamp's, read as the
	// publication date. Dropped: a work published that same year gets its
	// date from its record instead, which is better than a guess either way.
	if d := bibgen.ParseDate(strings.TrimSpace(m.Date)); d.Year > 0 && s.StampYears[d.Year] {
		m.Date = ""
	}
}
