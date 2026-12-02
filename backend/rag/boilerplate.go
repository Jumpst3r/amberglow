package rag

import (
	"regexp"
	"strings"
)

// edgeLines is how many non-empty lines at the top and bottom of each
// page are eligible for boilerplate detection. Most journal/conference
// templates put the running header in the first 1-2 lines and the
// footer / page number in the last 1-2; six covers the long tail —
// multi-line headers, copyright notices, ISBN strips, and ACM-style
// pages where pdftotext lands two figure caption lines above the
// running author byline before the body starts.
const edgeLines = 6

// boilerplateMinPages is the minimum number of pages a template must
// appear on before we treat it as recurring boilerplate. For very
// short documents (1-2 pages) we cannot detect repetition by frequency,
// and only the standalone-numeric-paragraph rule fires.
const boilerplateMinPages = 2

// boilerplateMinFraction is the share of pages a templated line must
// appear on (within the eligible top/bottom window) before it is
// classified as boilerplate. Set conservatively so a single recurring
// section name in a long document doesn't accidentally qualify.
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

// digitRun matches one or more decimal digits; used to template lines
// that vary only by page number ("Page 5 of 17" → "Page \d of \d").
var digitRun = regexp.MustCompile(`\d+`)

// pureNumeric matches a paragraph or line that is nothing but digits
// (and optional surrounding whitespace) — almost always a page number
// when seen on its own.
var pureNumeric = regexp.MustCompile(`^\s*\d+\s*$`)

// shortAlphaLine matches a short alphabetic-only line (no digits or
// punctuation other than spaces, hyphens and apostrophes), 1-3 words.
// Used to detect rotated running headers that pdftotext renders as
// single-word lines in the middle of a page (so they fall outside the
// edge-window-based boilerplate detector).
var shortAlphaLine = regexp.MustCompile(`^[A-Za-zÀ-ÿ][A-Za-zÀ-ÿ\s\-']{0,40}$`)

// bodyRecurringMinFraction is the page-coverage threshold for marking
// a short alphabetic line as a recurring body header. Set higher than
// boilerplateMinFraction because body-line matches are inherently
// noisier — a real word that happens to recur in three paragraphs
// must not be stripped.
const bodyRecurringMinFraction = 0.4

// bodyRecurringMinPages is the minimum absolute page-count a short
// alphabetic line must appear on before we strip it from the body.
const bodyRecurringMinPages = 3

// stripBoilerplate removes recurring header/footer lines and standalone
// page-number lines from each page. The detection is template-based:
// digit runs are masked to "\d" before counting, so "Page 5", "Page 6",
// "Page 7" all collapse to the same template. A template qualifies as
// boilerplate when it appears on at least boilerplateMinPages pages and
// at least boilerplateMinFraction of all pages.
//
// Only lines in the first and last edgeLines non-empty positions of
// each page are considered. Body paragraphs are never touched, so a
// recurring phrase in the prose will not be stripped accidentally.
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

	// Second pass: detect short alphabetic lines that recur on a
	// significant fraction of pages anywhere in the page body. These
	// are typically rotated running headers that pdftotext renders
	// out-of-position (e.g. a sideways "Money laundering risks"
	// rendered as three single-word lines mid-page). The edge-only
	// pass above cannot see them.
	out, bodyMeta := stripBodyRecurring(out)
	meta = append(meta, bodyMeta...)
	return out, meta
}

// stripBodyRecurring scans every non-empty line on every page, tallies
// how many distinct pages each short alphabetic line appears on, and
// drops lines that recur on bodyRecurringMinFraction of pages
// (subject to bodyRecurringMinPages). Long lines, lines containing
// digits, and lines with rich punctuation are exempt — only the
// 1-3 word residue of rotated headers qualifies.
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

// stripPageEdges removes top/bottom boilerplate and standalone numeric
// lines from a single page. Lines in the body (between the top and
// bottom edge windows) are preserved as-is. Standalone numeric lines
// are stripped wherever they appear, since a paragraph that is just
// "6" is essentially never useful — and is responsible for most of the
// spurious heading fusions.
func stripPageEdges(page string, boilerplate map[string]bool) string {
	lines := strings.Split(page, "\n")

	// Locate the indices of the first edgeLines and last edgeLines
	// non-empty lines.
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

// pureNumericParagraph reports whether the paragraph (one or more
// lines) collapses to a single numeric token. Used after
// fuseNumberedHeadings has had a chance to consume legitimate section
// numbers; any numeric paragraph that survives is almost always a
// page number that escaped the edge-based boilerplate strip.
func pureNumericParagraph(p string) bool {
	return pureNumeric.MatchString(strings.TrimSpace(p))
}

// captionParagraph reports whether the paragraph is a standalone
// figure/table/algorithm caption — e.g. "Figure 1. Framework for
// single-stepping SGX enclaves." or "TABLE 3. Machine learning
// methods used in AML domain.". Captions show up as orphan
// paragraphs after the body text wraps around the figure; they
// rarely answer retrieval queries and dilute the index.
//
// The check is intentionally narrow: only the first token is
// inspected, and only fixed strings followed by a number are
// matched. Bodies that mention "Figure 3" mid-sentence are not
// affected.
var captionLeader = regexp.MustCompile(`(?i)^(figure|fig\.|table|algorithm|algo\.|equation|eq\.)\s+\d+`)

func captionParagraph(p string) bool {
	t := strings.TrimSpace(collapseSpaces(p))
	return captionLeader.MatchString(t)
}

// frontMatterParagraph matches journal/conference front matter that
// pdftotext concatenates into a single paragraph: copyright notices,
// DOI strips, ISSN, ISBN, "Downloaded from <url>" stamps, and the
// erratum/correction notices Emerald embeds at the front of the PDF.
// These rarely answer retrieval queries.
var frontMatterPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\b(?:doi|isbn|issn)\s*[:#]?\s*\d`),
	regexp.MustCompile(`©\s*\d{4}`),
	regexp.MustCompile(`\bAll rights reserved\b`),
	regexp.MustCompile(`(?i)downloaded from\s+http`),
	regexp.MustCompile(`(?i)\bemerald publishing\b`),
	regexp.MustCompile(`\b\d{3,4}-\d{4}(?:-\d{3,4})?\b`),
}

// frontMatterParagraph reports whether the paragraph is dominated by
// publisher front-matter signals. Conservative: requires at least one
// strong publisher pattern AND a short paragraph (≤ 400 chars) so
// body text that briefly mentions a DOI is not stripped.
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

// dropCaptionAndFrontMatter returns the input list with figure/table
// captions and publisher front-matter paragraphs removed. The second
// return collects the dropped front-matter paragraphs (collapsed to
// single-line form) so callers can preserve them as document metadata.
// Captions are not collected — they are paper content removed only to
// keep retrieval clean, and re-attaching them as a meta blob would not
// be useful.
// tocLeaderRun matches the dotted leader of a table-of-contents line
// ("Adversary models ........... 8"). Five dots is far above anything
// that occurs in prose (an ellipsis is three).
var tocLeaderRun = regexp.MustCompile(`\.{5,}`)

// tocParagraph reports whether the paragraph is a table-of-contents
// fragment: at least two lines carrying dotted leaders, making up at
// least a third of the paragraph's lines. TOC pages produce chunks
// that are pure navigation noise — they embed poorly, answer nothing,
// and (because pdftotext reflows the dotted leaders differently from
// pdf.js) can never be verbatim-highlighted.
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

// Dropped paragraphs are replaced by a StreamBarrier: their text is
// still present on the rendered page between the neighbouring
// paragraphs, so the chunker must not merge across the gap.
func dropCaptionAndFrontMatter(paragraphs []string) ([]string, []string) {
	out := make([]string, 0, len(paragraphs))
	var meta []string
	for _, p := range paragraphs {
		if captionParagraph(p) || tocParagraph(p) {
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

// template normalises a line for cross-page comparison: trims
// whitespace, collapses internal whitespace runs to a single space,
// and replaces every digit run with the literal "\d" so that the only
// per-page variation (the page number) does not defeat the match.
// Returns "" for very short lines which are too noisy to template.
func template(s string) string {
	t := strings.TrimSpace(s)
	if t == "" {
		return ""
	}
	t = collapseSpaces(t)
	t = digitRun.ReplaceAllString(t, `\d`)
	if len(t) < 3 {
		// Templates of one or two characters generate too many false
		// positives (e.g. a stray "of" or punctuation glyph).
		return ""
	}
	return t
}
