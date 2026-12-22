package rag

import (
	"regexp"
	"strings"
	"unicode"
)

// edgeLines is how many non-empty lines at the top and bottom of each page
// are eligible for boilerplate detection. Most templates need 1-2; six covers
// multi-line headers, copyright and ISBN strips, and caption lines that land
// above a running byline.
const edgeLines = 6

// boilerplateMinPages is the minimum number of pages a template must appear
// on to count as recurring boilerplate.
const boilerplateMinPages = 2

// boilerplateMinFraction is the share of pages a templated edge line must
// appear on to count as boilerplate; high enough that a recurring section
// name does not qualify.
const boilerplateMinFraction = 0.3

// chapterHeaderMinRun is how many consecutive pages a line must head before
// it counts as a chapter's running header. Specifications and books print
// the current chapter's title atop every page of that chapter, which in a
// long document is far below boilerplateMinFraction of all pages; a section
// title, by contrast, never opens several pages in a row.
const chapterHeaderMinRun = 4

// longestRun is the length of the longest run of consecutive page indices.
func longestRun(pages []int) int {
	best, run := 0, 0
	for i, p := range pages {
		if i > 0 && p == pages[i-1]+1 {
			run++
		} else {
			run = 1
		}
		if run > best {
			best = run
		}
	}
	return best
}

// digitRun templates lines that vary only by page number
// ("Page 5 of 17" → "Page \d of \d").
var digitRun = regexp.MustCompile(`\d+`)

// pureNumeric matches a line that is nothing but digits, almost always a
// page number.
var pureNumeric = regexp.MustCompile(`^\s*\d+\s*$`)

// shortAlphaLine matches a short line of letters, spaces, hyphens and
// apostrophes: the residue of a rotated running header that pdftotext
// renders mid-page, outside the edge window.
var shortAlphaLine = regexp.MustCompile(`^[A-Za-zÀ-ÿ][A-Za-zÀ-ÿ\s\-']{0,40}$`)

// bodyRecurringMinFraction is the page-coverage threshold for a short
// alphabetic body line to count as a recurring header; higher than
// boilerplateMinFraction because body lines are noisier.
const bodyRecurringMinFraction = 0.4

// bodyRecurringMinPages is the minimum page count for stripping a short
// alphabetic body line.
const bodyRecurringMinPages = 3

// stripBoilerplate removes recurring header and footer lines from each page
// and returns the removed lines as metadata. Lines are compared by template
// (digit runs masked), and a template is boilerplate when it appears in the
// first or last edgeLines lines of at least boilerplateMinPages pages and
// boilerplateMinFraction of all pages, or heads chapterHeaderMinRun pages in
// a row. A second pass strips short recurring body lines
// (stripBodyRecurring).
func stripBoilerplate(pages []string) ([]string, []string) {
	if len(pages) == 0 {
		return pages, nil
	}

	templateCounts := map[string]int{}
	templateSample := map[string]string{} // representative actual line per template
	type pageEdges struct {
		top, bot []string // exact (untrimmed) lines as they appeared
	}
	edges := make([]pageEdges, len(pages))
	// topPages records, per template, the pages it heads — in page order —
	// so a chapter's running header can be recognised by its run.
	topPages := map[string][]int{}

	for pi, page := range pages {
		lines := strings.Split(page, "\n")
		nonEmpty := make([]string, 0, len(lines))
		for _, l := range lines {
			if strings.TrimSpace(l) != "" {
				nonEmpty = append(nonEmpty, l)
			}
		}
		n := len(nonEmpty)
		if n == 0 {
			continue
		}
		topN := edgeLines
		if topN > n {
			topN = n
		}
		botN := edgeLines
		if botN > n-topN {
			botN = n - topN
		}
		edges[pi].top = append([]string{}, nonEmpty[:topN]...)
		if botN > 0 {
			edges[pi].bot = append([]string{}, nonEmpty[n-botN:]...)
		}

		seen := map[string]bool{}
		for _, l := range edges[pi].top {
			t := template(l)
			if t == "" || seen[t] {
				continue
			}
			seen[t] = true
			templateCounts[t]++
			topPages[t] = append(topPages[t], pi)
			if _, ok := templateSample[t]; !ok {
				templateSample[t] = strings.TrimSpace(l)
			}
		}
		for _, l := range edges[pi].bot {
			t := template(l)
			if t == "" || seen[t] {
				continue
			}
			seen[t] = true
			templateCounts[t]++
			if _, ok := templateSample[t]; !ok {
				templateSample[t] = strings.TrimSpace(l)
			}
		}
	}

	threshold := int(float64(len(pages)) * boilerplateMinFraction)
	if threshold < boilerplateMinPages {
		threshold = boilerplateMinPages
	}
	boilerplate := map[string]bool{}
	var meta []string
	for tmpl, count := range templateCounts {
		if count >= threshold || longestRun(topPages[tmpl]) >= chapterHeaderMinRun {
			boilerplate[tmpl] = true
			if s := templateSample[tmpl]; s != "" {
				meta = append(meta, s)
			}
		}
	}

	out := make([]string, len(pages))
	for pi, page := range pages {
		out[pi] = stripPageEdges(page, boilerplate)
	}

	out, bodyMeta := stripBodyRecurring(out)
	meta = append(meta, bodyMeta...)
	return out, meta
}

// stripBodyRecurring drops short alphabetic lines (shortAlphaLine) that
// appear anywhere on at least bodyRecurringMinFraction of pages and
// bodyRecurringMinPages pages: rotated running headers rendered mid-page.
func stripBodyRecurring(pages []string) ([]string, []string) {
	if len(pages) < bodyRecurringMinPages {
		return pages, nil
	}
	pageCounts := map[string]int{}
	for _, page := range pages {
		seen := map[string]bool{}
		for _, line := range strings.Split(page, "\n") {
			t := strings.TrimSpace(line)
			if t == "" {
				continue
			}
			if !shortAlphaLine.MatchString(t) {
				continue
			}
			if seen[t] {
				continue
			}
			seen[t] = true
			pageCounts[t]++
		}
	}
	threshold := int(float64(len(pages)) * bodyRecurringMinFraction)
	if threshold < bodyRecurringMinPages {
		threshold = bodyRecurringMinPages
	}
	recurring := map[string]bool{}
	var meta []string
	for t, c := range pageCounts {
		if c >= threshold {
			recurring[t] = true
			meta = append(meta, t)
		}
	}
	if len(recurring) == 0 {
		return pages, nil
	}
	out := make([]string, len(pages))
	for pi, page := range pages {
		lines := strings.Split(page, "\n")
		keep := make([]string, 0, len(lines))
		for _, line := range lines {
			if recurring[strings.TrimSpace(line)] {
				continue
			}
			keep = append(keep, line)
		}
		out[pi] = strings.Join(keep, "\n")
	}
	return out, meta
}

// stripPageEdges removes boilerplate lines from the top and bottom edge
// windows of a page; body lines are kept as-is.
func stripPageEdges(page string, boilerplate map[string]bool) string {
	lines := strings.Split(page, "\n")

	var nonEmptyIdx []int
	for i, l := range lines {
		if strings.TrimSpace(l) != "" {
			nonEmptyIdx = append(nonEmptyIdx, i)
		}
	}
	n := len(nonEmptyIdx)
	if n == 0 {
		return page
	}
	topCutoff := edgeLines
	if topCutoff > n {
		topCutoff = n
	}
	botStart := n - edgeLines
	if botStart < topCutoff {
		botStart = topCutoff
	}
	topSet := map[int]bool{}
	for i := 0; i < topCutoff; i++ {
		topSet[nonEmptyIdx[i]] = true
	}
	botSet := map[int]bool{}
	for i := botStart; i < n; i++ {
		botSet[nonEmptyIdx[i]] = true
	}

	keep := make([]string, 0, len(lines))
	for i, l := range lines {
		if topSet[i] || botSet[i] {
			if boilerplate[template(l)] {
				continue
			}
		}
		keep = append(keep, l)
	}
	return strings.Join(keep, "\n")
}

// pureNumericParagraph reports whether the paragraph is a single number.
func pureNumericParagraph(p string) bool {
	return pureNumeric.MatchString(strings.TrimSpace(p))
}

// captionLeader matches a figure, table, listing, algorithm or equation
// reference at the very start of a text: the tag, its number, and panel
// letters or bracketed asides that belong to the reference ("Figure 3a",
// "Table 2 (left)").
var captionLeader = regexp.MustCompile(`(?i)^(?:figure|fig\.?|table|tbl\.?|listing|algorithm|algo\.?|alg\.?|equation|eq\.?)\s*\d+(?:[.\-–]\d+)*(?:[a-z]\b)?\s*(?:\([^()]{1,30}\)\s*)*`)

// runningTextMinWords is how many words must follow a reference for
// lowercase text without a sentence end to count as running text cut off
// mid-sentence; fewer are a lowercase title ("Algorithm 2 order oblivious
// loss").
const runningTextMinWords = 7

// opensWithCaption reports whether text is a figure, table, listing,
// algorithm or equation caption, which dilutes the index, rather than prose
// that happens to open with such a reference.
//
// What follows the number decides. A caption goes on with punctuation
// ("Table 3: ...", "Fig. 2. ...", "Table 4 | ...") or a capitalised title
// ("Figure 3 Overview of the system"), or is the bare tag. Running text goes
// on in lowercase ("Figure 3 shows ...", "Table 2 and Table 3 ...") or with
// the punctuation of a sentence the reference is part of ("Table 3, which",
// "Fig. 2) and", "Table 2's rows").
func opensWithCaption(text string) bool {
	t := strings.TrimSpace(collapseSpaces(text))
	loc := captionLeader.FindStringIndex(t)
	if loc == nil {
		return false
	}
	rest := t[loc[1]:]
	r := firstRune(rest)
	switch {
	case r == 0:
		return true
	case strings.ContainsRune(",;)'’", r):
		return false
	case !unicode.IsLower(r):
		return true
	}
	return !strings.Contains(rest, ". ") && !endsInSentencePunct(rest) &&
		len(strings.Fields(rest)) < runningTextMinWords
}

// frontMatterPatterns match publisher front matter: copyright notices, DOI,
// ISSN and ISBN strips, "Downloaded from <url>" stamps, and the publisher
// notices some journals embed at the front of the PDF.
var frontMatterPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\b(?:doi|isbn|issn)\s*[:#]?\s*\d`),
	regexp.MustCompile(`©\s*\d{4}`),
	regexp.MustCompile(`\bAll rights reserved\b`),
	regexp.MustCompile(`(?i)downloaded from\s+http`),
	regexp.MustCompile(`(?i)\bemerald publishing\b`),
	regexp.MustCompile(`\b\d{3,4}-\d{4}(?:-\d{3,4})?\b`),
}

// frontMatterParagraph reports whether a short paragraph (at most 400
// runes, so body text that mentions a DOI survives) matches a front-matter
// pattern.
func frontMatterParagraph(p string) bool {
	t := strings.TrimSpace(collapseSpaces(p))
	if t == "" {
		return false
	}
	if len([]rune(t)) > 400 {
		return false
	}
	for _, re := range frontMatterPatterns {
		if re.MatchString(t) {
			return true
		}
	}
	return false
}

// tocLeaderRun matches the dotted leader of a table-of-contents line
// ("Adversary models ........... 8"). Five dots is far above anything
// that occurs in prose (an ellipsis is three).
var tocLeaderRun = regexp.MustCompile(`\.{5,}`)

// tocParagraph reports whether the paragraph is a table-of-contents
// fragment: at least two lines with dotted leaders, making up at least a
// third of its lines. Such chunks answer nothing and cannot be highlighted
// (pdftotext and pdf.js reflow the leaders differently).
func tocParagraph(p string) bool {
	lines := splitNonEmptyLines(p)
	if len(lines) == 0 {
		return false
	}
	leaders := 0
	for _, l := range lines {
		if tocLeaderRun.MatchString(l) {
			leaders++
		}
	}
	return leaders >= 2 && leaders*3 >= len(lines)
}

// dropCaptionAndFrontMatter replaces captions, table-of-contents fragments
// and front-matter paragraphs with a StreamBarrier (their text is still on
// the page between the neighbours). The second return holds the front matter,
// collapsed to one line each, for the document-metadata entry.
func dropCaptionAndFrontMatter(paragraphs []string) ([]string, []string) {
	out := make([]string, 0, len(paragraphs))
	var meta []string
	for _, p := range paragraphs {
		if opensWithCaption(p) || tocParagraph(p) {
			out = append(out, StreamBarrier)
			continue
		}
		if frontMatterParagraph(p) {
			meta = append(meta, collapseSpaces(p))
			out = append(out, StreamBarrier)
			continue
		}
		out = append(out, p)
	}
	return out, meta
}

// template normalises a line for cross-page comparison: whitespace
// collapsed and digit runs replaced by "\d", so page numbers do not defeat
// the match. Returns "" for lines under three characters, which are too
// noisy.
func template(s string) string {
	t := strings.TrimSpace(s)
	if t == "" {
		return ""
	}
	t = collapseSpaces(t)
	t = digitRun.ReplaceAllString(t, `\d`)
	if len(t) < 3 {
		return ""
	}
	return t
}
