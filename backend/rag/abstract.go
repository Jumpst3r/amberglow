package rag

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// abstractTerminators are leading tokens that mark the end of an abstract in
// ACM/IEEE/Springer templates. When an item under the "abstract" heading
// starts with one of these, collection stops — these sections are reliably
// emitted by publisher templates immediately after the abstract proper.
var abstractTerminators = []string{
	"ccs concepts",
	"keywords",
	"key words",
	"index terms",
	"general terms",
	"categories and subject descriptors",
	"acm reference format",
	"acm reference",
	"reference format",
	"1 introduction",
	"i. introduction",
	"introduction",
}

// abstractBoilerplatePrefixes mark items that are footnotes, affiliation
// notes or license strips co-located with the abstract block. They appear
// under the abstract heading because the PDF emits them between the title
// and the abstract body, but they are not part of the abstract itself.
var abstractBoilerplatePrefixes = []string{
	"∗", "*", "†", "‡", "§", "¶",
	"this work is licensed",
	"permission to make digital",
	"copyright",
	"©",
	"asia ccs",
	"isbn",
	"https://doi.org/",
	"doi:",
}

const (
	// abstractMinChars is the shortest text we accept as an abstract. Any
	// shorter and we are looking at a stray heading, an author line, or a
	// figure sublabel that the reading-order sort filed under "Abstract".
	abstractMinChars = 120
	// abstractFallbackMinChars is the bar for the structural fallback,
	// which has no heading to anchor on and so must be more conservative.
	abstractFallbackMinChars = 250
	// abstractFragmentMaxChars bounds items short enough to be an author
	// line ("Chaowei Xiao 1") or a figure sublabel ("(a) Vanilla System")
	// rather than abstract prose.
	abstractFragmentMaxChars = 60
	// abstractMaxChars guards against a runaway collection swallowing the
	// body of the paper when the terminating heading is missed.
	abstractMaxChars = 6000
)

// isAbstractTerminator reports whether the item's text begins a post-abstract
// section like CCS CONCEPTS, KEYWORDS, or the ACM Reference Format block.
func isAbstractTerminator(text string) bool {
	lower := strings.ToLower(strings.TrimSpace(text))
	for _, t := range abstractTerminators {
		if !strings.HasPrefix(lower, t) {
			continue
		}
		// The marker must be a whole token: templates follow it with a
		// space, a colon, a period or a dash ("Index Terms—security"),
		// never with more letters.
		rest := lower[len(t):]
		if rest == "" {
			return true
		}
		r, _ := utf8.DecodeRuneInString(rest)
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			return true
		}
	}
	return false
}

// isAbstractBoilerplate reports whether the item looks like a footnote,
// affiliation note, or license strip that publishers place adjacent to the
// abstract but which is not itself abstract content.
func isAbstractBoilerplate(text string) bool {
	lower := strings.ToLower(strings.TrimSpace(text))
	if lower == "" {
		return true
	}
	for _, p := range abstractBoilerplatePrefixes {
		if strings.HasPrefix(lower, strings.ToLower(p)) {
			return true
		}
	}
	return false
}

// isAbstractFragment reports whether the item is too short and too
// unsentence-like to open an abstract — an author line, an affiliation, a
// figure sublabel. Such items land under the "Abstract" heading when the
// page's reading-order sort files a centred title-block element into the
// wrong column, which puts the heading in the middle of page 1.
func isAbstractFragment(text string) bool {
	t := strings.TrimSpace(text)
	if utf8.RuneCountInString(t) > abstractFragmentMaxChars {
		return false
	}
	return !strings.HasSuffix(t, ".") && !strings.HasSuffix(t, "?") && !strings.HasSuffix(t, "!")
}

// opensAbstract reports whether text can be the first words of an abstract:
// it must not begin mid-sentence. A lowercase opening means the reading-order
// sort handed us the tail of a paragraph that started elsewhere on the page.
func opensAbstract(text string) bool {
	r, _ := utf8.DecodeRuneInString(strings.TrimSpace(text))
	return r != utf8.RuneError && !unicode.IsLower(r)
}

// validAbstract joins the collected parts and returns them only if the
// result reads like an abstract: long enough, not absurdly long, and
// starting at a sentence boundary. Leading fragments (author names,
// sublabels) are dropped before the check.
func validAbstract(parts []string) string {
	for len(parts) > 0 && isAbstractFragment(parts[0]) {
		parts = parts[1:]
	}
	if len(parts) == 0 || !opensAbstract(parts[0]) {
		return ""
	}
	joined := strings.TrimSpace(strings.Join(parts, " "))
	n := utf8.RuneCountInString(joined)
	if n < abstractMinChars || n > abstractMaxChars {
		return ""
	}
	return joined
}

// isAbstractHeading reports whether a heading names the abstract section.
func isAbstractHeading(heading string) bool {
	h := strings.ToLower(strings.TrimSpace(heading))
	return h == "abstract" || h == "abstract."
}

// isSectionHeading reports whether the item carries a real section heading —
// anything other than the synthetic metadata entry, the abstract heading, or
// no heading at all.
func isSectionHeading(heading string) bool {
	h := strings.TrimSpace(heading)
	return h != "" && h != MetaHeading && !isAbstractHeading(h)
}

// ExtractAbstract scans structured DocItems for the abstract section.
//
// Pass 1 looks for a heading matching "abstract" and collects text until the
// next heading or a known post-abstract section marker (CCS CONCEPTS,
// KEYWORDS, ACM Reference Format, Introduction). Footnotes, affiliation
// notes and license boilerplate co-located with the abstract block are
// skipped. Pass 2 scans early paragraphs for an inline "Abstract" prefix.
//
// Every candidate is validated (see validAbstract): a page whose centred
// title-block elements were sorted into a phantom middle column puts the
// "Abstract" heading *after* the abstract body, so the heading passes can
// collect author names and mid-sentence column tails instead of the
// abstract. When they do, pass 3 falls back to the structure of page 1:
// the first substantial paragraph that precedes the first real section
// heading is the abstract. Returns "" if no abstract can be identified.
func ExtractAbstract(items []DocItem) string {
	if abstract := abstractByHeading(items); abstract != "" {
		return abstract
	}
	if abstract := abstractByPrefix(items); abstract != "" {
		return abstract
	}
	return abstractByPosition(items)
}

// abstractByHeading collects the items filed under an "Abstract" heading.
func abstractByHeading(items []DocItem) string {
	inAbstract := false
	var parts []string
	for _, it := range items {
		if isAbstractHeading(it.Heading) {
			inAbstract = true
			if t := strings.TrimSpace(it.Text); t != "" && !isAbstractBoilerplate(t) && !isAbstractTerminator(t) {
				parts = append(parts, t)
			}
			continue
		}
		if inAbstract {
			if it.Heading != "" {
				break // next named section
			}
			t := strings.TrimSpace(it.Text)
			if t == "" {
				continue
			}
			if isAbstractTerminator(t) {
				break
			}
			if isAbstractBoilerplate(t) {
				continue
			}
			parts = append(parts, t)
		}
	}
	return validAbstract(parts)
}

// abstractByPrefix handles templates that inline the word "Abstract" at the
// head of the abstract paragraph instead of emitting it as a heading.
func abstractByPrefix(items []DocItem) string {
	limit := 10
	if len(items) < limit {
		limit = len(items)
	}
	for i, it := range items[:limit] {
		t := strings.TrimSpace(it.Text)
		lower := strings.ToLower(t)
		if !strings.HasPrefix(lower, "abstract") {
			continue
		}
		after := strings.TrimSpace(t[len("abstract"):])
		after = strings.TrimLeft(after, "—–-.: \n")
		if len(after) <= 50 {
			continue
		}
		collected := []string{after}
		for _, next := range items[i+1:] {
			nt := strings.TrimSpace(next.Text)
			if nt == "" {
				continue
			}
			if isAbstractTerminator(nt) {
				break
			}
			if next.Heading != "" && !isAbstractHeading(next.Heading) {
				break
			}
			if isAbstractBoilerplate(nt) {
				continue
			}
			collected = append(collected, nt)
		}
		if abstract := validAbstract(collected); abstract != "" {
			return abstract
		}
	}
	return ""
}

// abstractByPosition recovers the abstract from page-1 structure when the
// "Abstract" heading is missing or misplaced: it is the first substantial
// paragraph before the first real section heading. Continuation paragraphs
// are appended only while the text is left hanging mid-sentence, so a
// following unrelated block is never swallowed.
func abstractByPosition(items []DocItem) string {
	var parts []string
	for _, it := range items {
		if isSectionHeading(it.Heading) {
			break // reached "1 Introduction" and friends — too late
		}
		t := strings.TrimSpace(it.Text)
		if t == "" || it.Page > 1 || it.Heading == MetaHeading {
			continue
		}
		if isAbstractBoilerplate(t) || isAbstractTerminator(t) {
			continue
		}
		if len(parts) == 0 {
			if utf8.RuneCountInString(t) < abstractFallbackMinChars || !opensAbstract(t) {
				continue
			}
			parts = append(parts, t)
			continue
		}
		if !endsMidSentence(parts[len(parts)-1]) {
			break
		}
		parts = append(parts, t)
	}
	return validAbstract(parts)
}
