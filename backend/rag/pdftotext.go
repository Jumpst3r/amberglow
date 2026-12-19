package rag

import (
	"context"
	"fmt"
	"github.com/Jumpst3r/amberglow/backend/jobs"
	"github.com/Jumpst3r/amberglow/backend/parserexec"
	"io"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// minTextExtractableChars is the threshold below which we treat a PDF as
// scanned/image-only. Two pages of body text are plenty to clear this bar
// for any text-extractable document; scanned PDFs typically yield zero
// non-whitespace output.
const minTextExtractableChars = 100

// pdftotextTimeout bounds pathological inputs (broken xref tables, parser
// loops in older poppler versions); normal PDFs finish in seconds.
const pdftotextTimeout = 60 * time.Second

// ErrScannedPDF is returned by the extractors when a PDF yields no
// extractable text. Callers translate this into a user-visible error;
// scanned PDFs are explicitly unsupported (no OCR fallback).
var ErrScannedPDF = jobs.Public("PDF appears to be scanned or image-only; OCR is not supported", nil)

// runPdftotext invokes `pdftotext [extra...] path -` and returns stdout.
// Default (reading-order) mode handles two-column papers better than
// `-layout` (interleaves columns) or `-raw` (keeps line-break hyphens).
func runPdftotext(path string, extra ...string) (string, error) {
	return runPdftotextWatched(path, nil, extra...)
}

// runPdftotextWatched is runPdftotext with stdout also passed through watch
// as it arrives, so a caller can follow a long run (see pageCounter).
func runPdftotextWatched(path string, watch io.Writer, extra ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), pdftotextTimeout)
	defer cancel()

	args := append([]string{}, extra...)
	args = append(args, path, "-")

	// parserexec supplies the scrubbed environment and rlimits; poppler is
	// reading an untrusted upload here.
	if watch == nil {
		out, err := parserexec.Output(ctx, "pdftotext", args...)
		if err != nil {
			return "", err
		}
		return string(out), nil
	}
	cmd, cancelCmd, err := parserexec.Command(ctx, parserexec.Limits{}, "pdftotext", args...)
	if err != nil {
		return "", err
	}
	defer cancelCmd()
	// Capped as parserexec.Output caps it: the output is held here, in the
	// worker's memory.
	stdout := &parserexec.CappedBuffer{Max: parserexec.DefaultStdoutBytes, Stop: true, OnOver: cancel}
	stderr := &parserexec.CappedBuffer{Max: 64 << 10}
	cmd.Stdout = io.MultiWriter(stdout, watch)
	cmd.Stderr = stderr
	err = cmd.Run()
	if stdout.Over {
		return "", fmt.Errorf("pdftotext: %w", parserexec.ErrOutputTooLarge)
	}
	if err != nil {
		return "", fmt.Errorf("pdftotext: %w (stderr: %s)", err, strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), nil
}

// TextIsExtractable reports whether pdftotext output for a PDF's first two
// pages (as pdfinspect returns them) holds at least minTextExtractableChars
// non-whitespace characters; scanned PDFs fail it.
func TextIsExtractable(firstPages string) bool {
	return countNonWhitespace(firstPages) >= minTextExtractableChars
}

// ExtractFirstPageText returns the text of page 1, the input to title/author
// inference and DOI extraction. Returns ErrScannedPDF when the page yields no
// text.
func ExtractFirstPageText(path string) (string, error) {
	out, err := runPdftotext(path, "-f", "1", "-l", "1")
	if err != nil {
		return "", err
	}
	return FirstPageTextFrom(out)
}

// FirstPageTextFrom is ExtractFirstPageText over pdftotext output the caller
// already has. Only the first page of raw is used, so output covering more
// pages is fine.
func FirstPageTextFrom(raw string) (string, error) {
	page, _, _ := strings.Cut(raw, "\f")
	text := strings.TrimSpace(sanitizeUTF8(page))
	if countNonWhitespace(text) == 0 {
		return "", ErrScannedPDF
	}
	return text, nil
}

// ExtractFullTextWithMeta extracts the entire PDF and returns one DocItem per
// paragraph, with its page number and the active section breadcrumb (e.g.
// "4 Evaluation > 4.2 Strlen Attack").
//
// Pages are rebuilt in reading order (extractBboxPages), stripped of
// recurring headers and footers (stripBoilerplate), split into dehyphenated
// paragraphs with section numbers fused onto their titles (splitParagraphs),
// and run through heading detection and a section stack.
//
// The second return is the page-1 text, the DOI fallback when the DBLP
// cross-check misses. The third holds the boilerplate and front-matter
// strings stripped from the body (running headers/footers, copyright/DOI/ISBN
// strips, "Downloaded from …" stamps), so a caller can index them as a
// separate retrieval entry.
//
// Returns ErrScannedPDF when the document yields no extractable text.
func ExtractFullTextWithMeta(path string) ([]DocItem, string, []string, error) {
	return extractFullTextWithMeta(path, nil)
}

// extractFullTextWithMeta is ExtractFullTextWithMeta that calls onPage with
// the number of pages pdftotext has written so far, as it writes them.
func extractFullTextWithMeta(path string, onPage func(pages int)) ([]DocItem, string, []string, error) {
	pages, blockMeta, err := extractBboxPages(path, onPage)
	if err != nil {
		return nil, "", nil, err
	}
	totalChars := 0
	for _, p := range pages {
		totalChars += countNonWhitespace(p)
	}
	if totalChars == 0 {
		return nil, "", nil, ErrScannedPDF
	}

	pages, meta := stripBoilerplate(pages)
	meta = append(meta, blockMeta...)

	var items []DocItem
	var page1 strings.Builder
	stack := newSectionStack()

	for pageIdx, page := range pages {
		if strings.TrimSpace(page) == "" {
			continue
		}
		pageNum := pageIdx + 1
		if pageNum == 1 {
			page1.WriteString(strings.ReplaceAll(page, StreamBarrier, ""))
		}

		paragraphs := splitParagraphs(page)
		// Standalone numbers left after fusion are page numbers the
		// boilerplate strip missed. They stay on the rendered page, so a
		// StreamBarrier keeps their neighbours unmergeable.
		paragraphs = dropNumericParagraphs(paragraphs)
		// Captions and publisher front matter carry little retrieval
		// signal.
		var fmMeta []string
		paragraphs, fmMeta = dropCaptionAndFrontMatter(paragraphs)
		meta = append(meta, fmMeta...)
		barrierNext := false
		for pi, paragraph := range paragraphs {
			if paragraph == StreamBarrier {
				barrierNext = true
				continue
			}
			lines := splitNonEmptyLines(paragraph)
			if len(lines) == 0 {
				continue
			}

			// A paragraph opening with a short heading-shaped line is a
			// section title plus body. The candidate is rejected when its
			// body or the following paragraph is tabular: a column header
			// like "1 WiFi LTE" would otherwise corrupt the section stack
			// for every chunk that follows.
			first := lines[0]
			if len(first) <= 100 {
				if heading, ok := DetectHeading(first); ok {
					accept := false
					if len(lines) > 1 {
						accept = looksLikeProse(lines[1:])
					} else if isTerminalHeadingLine(first) {
						// Terminal sections (References, Appendix, ...)
						// are unambiguous and often end a page with their
						// body on the next one, where the lookahead
						// would find nothing.
						accept = true
					} else {
						accept = nextParagraphLooksProse(paragraphs, pi)
					}
					if accept {
						stack.push(heading)
						if len(lines) == 1 {
							continue
						}
						lines = lines[1:]
					}
				}
			}

			// pdftotext sometimes emits a section title as the last line
			// of the preceding paragraph. It is pushed after this
			// paragraph is emitted under the previous heading.
			var pendingHeading string
			if len(lines) >= 2 {
				last := lines[len(lines)-1]
				if len(last) <= 100 {
					if heading, ok := DetectHeading(last); ok {
						if nextParagraphLooksProse(paragraphs, pi) {
							pendingHeading = heading
							lines = lines[:len(lines)-1]
						}
					}
				}
			}

			text := sanitizeUTF8(strings.Join(lines, " "))
			text = collapseSpaces(text)
			if text != "" {
				items = append(items, DocItem{
					Text:        text,
					Page:        pageNum,
					Heading:     stack.breadcrumb(),
					NoMergePrev: barrierNext,
				})
				barrierNext = false
			}
			if pendingHeading != "" {
				stack.push(pendingHeading)
			}
		}
	}

	if len(items) == 0 {
		return nil, "", nil, ErrScannedPDF
	}
	meta = dedupeMeta(meta)
	return items, strings.TrimSpace(sanitizeUTF8(page1.String())), meta, nil
}

// sectionNumber matches a paragraph that contains only a section
// number, Arabic ("2", "3.1") or Roman ("I.", "VIII."). pdftotext's
// default mode emits the number and the section title as two
// paragraphs separated by a blank line; fuseNumberedHeadings stitches
// them back together so DetectHeading can recognise the combined
// "2 Background and Related Work" or "I. INTRODUCTION" form.
var sectionNumber = regexp.MustCompile(`^(?:\d+(?:\.\d+)*\.?|[IVXLCDM]+\.)$`)

// splitParagraphs breaks a page into blank-line-separated paragraphs,
// dehyphenating at line breaks ("side-\nchannel").
//
// Number-only paragraphs are fused with the following paragraph only
// when the join itself parses as a heading, so page numbers like "6"
// at the bottom of a page are not glued onto the next page's body.
func splitParagraphs(page string) []string {
	var raw []string
	var current []string
	flush := func() {
		if len(current) > 0 {
			raw = append(raw, joinParagraphLines(current))
			current = nil
		}
	}
	for _, line := range strings.Split(page, "\n") {
		if strings.TrimSpace(line) == "" {
			flush()
			continue
		}
		current = append(current, line)
	}
	flush()
	raw = fuseNumberedHeadings(raw)
	raw = splitOnEmbeddedHeadings(raw)
	return raw
}

// splitOnEmbeddedHeadings splits a paragraph at inner lines DetectHeading
// recognises. Some journal layouts put headings flush against body text with
// no blank line, so one paragraph can hold several sections. The length cap
// matches the first/last-line gate in extractFullTextWithMeta.
func splitOnEmbeddedHeadings(paragraphs []string) []string {
	out := make([]string, 0, len(paragraphs))
	for _, p := range paragraphs {
		lines := strings.Split(p, "\n")
		if len(lines) <= 1 {
			out = append(out, p)
			continue
		}
		// The first and last lines are handled by the first/last-line gate.
		var splits []int
		for i := 1; i < len(lines)-1; i++ {
			t := strings.TrimSpace(lines[i])
			if t == "" || len(t) > 100 {
				continue
			}
			if _, ok := DetectHeading(t); ok {
				splits = append(splits, i)
			}
		}
		if len(splits) == 0 {
			out = append(out, p)
			continue
		}
		start := 0
		for _, idx := range splits {
			before := strings.Join(lines[start:idx], "\n")
			if strings.TrimSpace(before) != "" {
				out = append(out, before)
			}
			out = append(out, lines[idx])
			start = idx + 1
		}
		tail := strings.Join(lines[start:], "\n")
		if strings.TrimSpace(tail) != "" {
			out = append(out, tail)
		}
	}
	return out
}

// joinParagraphLines joins the lines of a paragraph, dehyphenating at
// line breaks: a trailing "-" followed by a lowercase letter on the
// next line is dropped and the two halves are concatenated directly.
// Lines are otherwise re-joined with a literal "\n" so downstream
// callers (DetectHeading, splitNonEmptyLines) see the original
// structure.
func joinParagraphLines(lines []string) string {
	var b strings.Builder
	for i, line := range lines {
		if i == 0 {
			b.WriteString(line)
			continue
		}
		prev := lines[i-1]
		trimmedPrev := strings.TrimRight(prev, " \t")
		trimmedNext := strings.TrimLeft(line, " \t")
		if strings.HasSuffix(trimmedPrev, "-") && len(trimmedNext) > 0 && unicode.IsLower([]rune(trimmedNext)[0]) {
			// Rewrite the buffer's tail: drop the trailing hyphen, no separator.
			cur := b.String()
			cur = strings.TrimRight(cur, " \t")
			cur = strings.TrimSuffix(cur, "-")
			b.Reset()
			b.WriteString(cur)
			b.WriteString(trimmedNext)
			continue
		}
		b.WriteByte('\n')
		b.WriteString(line)
	}
	return b.String()
}

func fuseNumberedHeadings(paragraphs []string) []string {
	out := make([]string, 0, len(paragraphs))
	for i := 0; i < len(paragraphs); i++ {
		p := paragraphs[i]
		trimmed := strings.TrimSpace(p)
		if sectionNumber.MatchString(trimmed) && i+1 < len(paragraphs) {
			next := paragraphs[i+1]
			nextFirst := firstLine(next)
			// Terminal sections (Acknowledgments, References, ...)
			// rarely carry a number, so "17 Acknowledgements" is a page
			// number next to the heading; dropNumericParagraphs drops it.
			if isTerminalHeadingLine(nextFirst) {
				out = append(out, p)
				continue
			}
			candidate := trimmed + " " + nextFirst
			if _, ok := DetectHeading(candidate); ok {
				rest := strings.TrimPrefix(next, nextFirst)
				out = append(out, candidate+rest)
				i++
				continue
			}
		}
		out = append(out, p)
	}
	return out
}

func firstLine(p string) string {
	if idx := strings.IndexByte(p, '\n'); idx >= 0 {
		return strings.TrimSpace(p[:idx])
	}
	return strings.TrimSpace(p)
}

// splitNonEmptyLines returns the paragraph's lines with each one trimmed
// and any empty entries discarded.
func splitNonEmptyLines(paragraph string) []string {
	var out []string
	for _, line := range strings.Split(paragraph, "\n") {
		if t := strings.TrimSpace(line); t != "" {
			out = append(out, t)
		}
	}
	return out
}

// collapseSpaces normalises runs of whitespace to a single space and trims.
func collapseSpaces(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	prevSpace := false
	for _, r := range s {
		if unicode.IsSpace(r) {
			if !prevSpace {
				b.WriteByte(' ')
				prevSpace = true
			}
			continue
		}
		b.WriteRune(r)
		prevSpace = false
	}
	return strings.TrimSpace(b.String())
}

// Footnote-marker digits are deliberately kept in the body text: the frontend
// highlights a chunk by a contiguous substring match against pdf.js's text,
// and removing a digit pdf.js still renders breaks the match.

// minProseLookaheadChars is the length a following paragraph needs to count
// as evidence of prose; shorter fragments like "Server\n[s]" pass the word
// test but are table cells.
const minProseLookaheadChars = 60

// dropNumericParagraphs replaces single-number paragraphs with a
// StreamBarrier. It runs after fuseNumberedHeadings, so section numbers are
// already fused into headings and what is left are page numbers. The barrier
// records that the token still sits between its neighbours on the page.
func dropNumericParagraphs(paragraphs []string) []string {
	out := make([]string, 0, len(paragraphs))
	for _, p := range paragraphs {
		if pureNumericParagraph(p) {
			out = append(out, StreamBarrier)
			continue
		}
		out = append(out, p)
	}
	return out
}

// nextParagraphLooksProse reports whether the first paragraph after pi of at
// least minProseLookaheadChars is running text. It validates single-line
// headings: "3 Background" is followed by prose, a table cell reading
// "1 WiFi LTE" by more cells.
func nextParagraphLooksProse(paragraphs []string, pi int) bool {
	for j := pi + 1; j < len(paragraphs); j++ {
		next := splitNonEmptyLines(paragraphs[j])
		if len(next) == 0 {
			continue
		}
		joinedLen := 0
		for _, l := range next {
			joinedLen += len(l)
		}
		if joinedLen < minProseLookaheadChars {
			continue
		}
		return looksLikeProse(next)
	}
	return false
}

// looksLikeProse reports whether at least half the tokens are words
// (isAlphaToken); table rows are mostly digits, separators and one-letter
// cells.
func looksLikeProse(lines []string) bool {
	joined := strings.Join(lines, " ")
	tokens := strings.Fields(joined)
	if len(tokens) == 0 {
		return false
	}
	alpha := 0
	for _, t := range tokens {
		if isAlphaToken(t) {
			alpha++
		}
	}
	return alpha*2 >= len(tokens) // ≥ 50% alphabetic tokens
}

// isAlphaToken reports whether the token contains at least two
// consecutive letters and no internal digits: a coarse "is this a
// real word" gate.
func isAlphaToken(t string) bool {
	letters := 0
	hasDigit := false
	for _, r := range t {
		if unicode.IsLetter(r) {
			letters++
		} else if unicode.IsDigit(r) {
			hasDigit = true
		}
	}
	return letters >= 2 && !hasDigit
}

// dedupeMeta returns the space-collapsed, non-empty entries of in without
// duplicates, in first-seen order; the boilerplate passes overlap.
func dedupeMeta(in []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, s := range in {
		key := collapseSpaces(s)
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, key)
	}
	return out
}

// countNonWhitespace returns the number of non-whitespace runes in s.
func countNonWhitespace(s string) int {
	n := 0
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if !unicode.IsSpace(r) {
			n++
		}
		i += size
	}
	return n
}
