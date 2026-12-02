package rag

import (
	"bytes"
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

// pdftotextTimeout caps how long the CLI is allowed to run. Even on a
// 200 MB upload, pdftotext finishes in seconds; the timeout exists only
// to bound pathological inputs (broken xref tables, infinite parsing
// loops in older poppler versions).
const pdftotextTimeout = 60 * time.Second

// ErrScannedPDF is returned by the extractors when a PDF yields no
// extractable text. Callers translate this into a user-visible error;
// scanned PDFs are explicitly unsupported (no OCR fallback).
var ErrScannedPDF = jobs.Public("PDF appears to be scanned or image-only; OCR is not supported", nil)

// runPdftotext invokes `pdftotext [extra...] path -` and returns stdout.
// The "-" target sends output to stdout so we never touch a temp file on
// disk. Default (reading-order) mode is used because pdftotext's column
// detector and inter-line de-hyphenation produce far better results on
// two-column academic papers than `-layout` (which interleaves columns
// line-by-line) or `-raw` (which preserves stream order with hyphens).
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
	var stdout, stderr bytes.Buffer
	cmd.Stdout = io.MultiWriter(&stdout, watch)
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("pdftotext: %w (stderr: %s)", err, strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), nil
}

// IsTextExtractable returns true when pdftotext can pull at least
// minTextExtractableChars non-whitespace characters from the first
// two pages. Used as a fast probe before committing to the full
// extraction; image-only / scanned PDFs always return false.
func IsTextExtractable(path string) bool {
	out, err := runPdftotext(path, "-f", "1", "-l", "2")
	if err != nil {
		return false
	}
	return TextIsExtractable(out)
}

// TextIsExtractable applies IsTextExtractable's test to pdftotext output the
// caller already has (the first two pages, as pdfinspect returns them).
func TextIsExtractable(firstPages string) bool {
	return countNonWhitespace(firstPages) >= minTextExtractableChars
}

// ExtractFirstPageText returns the body text of page 1, used by the
// upload UX for title/author inference and as the input to DOI
// extraction. Returns ErrScannedPDF when the page yields no text.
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

// ExtractFullText runs pdftotext over the entire PDF and returns one
// DocItem per paragraph, with page numbers populated and the active
// section breadcrumb (e.g. "4 Evaluation > 4.2 Strlen Attack") stamped
// on each item.
//
// The pipeline is:
//
//  1. Split the raw output on form-feed into pages.
//  2. Strip running headers/footers and standalone page-number lines
//     by templating recurring top/bottom lines across pages.
//  3. Split each page into paragraphs (blank-line separated), with a
//     dehyphenation pass that drops trailing hyphens at line breaks
//     before a lowercase continuation.
//  4. Fuse standalone section-number paragraphs ("2") with the next
//     paragraph only when the join would itself be a heading.
//  5. Detect the heading on the opening line of each paragraph,
//     maintain a section stack, and stamp the breadcrumb on each
//     emitted DocItem.
//
// The second return is the raw page-1 text — used as the DOI fallback
// when DBLP cross-check misses.
//
// Returns ErrScannedPDF when the document yields no extractable text.
func ExtractFullText(path string) ([]DocItem, string, error) {
	items, page1, _, err := ExtractFullTextWithMeta(path)
	return items, page1, err
}

// ExtractFullTextWithMeta is identical to ExtractFullText but also
// returns the boilerplate / front-matter strings that were stripped
// from the body during extraction (recurring headers/footers, rotated
// running titles, copyright/DOI/ISBN strips, "Downloaded from …"
// stamps). Useful for callers that want to surface the document's
// peripheral metadata as a separate retrieval entry rather than
// discard it entirely.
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
		// Drop standalone numeric paragraphs that survived fusion —
		// these are page numbers that the edge-based boilerplate
		// strip didn't catch (e.g. a footer that varied too much
		// across pages to qualify as a recurring template). The
		// dropped text stays on the rendered page, so a StreamBarrier
		// takes its place to keep the neighbours unmergeable.
		paragraphs = dropNumericParagraphs(paragraphs)
		// Drop standalone figure/table/algorithm captions and
		// publisher front matter (DOI strips, copyright, "Downloaded
		// from …", erratum notices) — they rarely carry retrieval
		// signal and pollute the index with low-value chunks.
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

			// Heading detection: a paragraph that opens with a short
			// line matching DetectHeading is treated as a section title
			// followed by its body. Single-line headings (no body in
			// the same paragraph) just update the active heading. The
			// candidate is rejected when its own body or the following
			// paragraph is clearly tabular — table column headers like
			// "1 WiFi LTE" sandwiched between rows of numbers would
			// otherwise corrupt the section stack for every chunk
			// that follows.
			first := lines[0]
			if len(first) <= 100 {
				if heading, ok := DetectHeading(first); ok {
					accept := false
					if len(lines) > 1 {
						accept = looksLikeProse(lines[1:])
					} else if isTerminalHeadingLine(first) {
						// Terminal sections (References, Bibliography,
						// Acknowledgments, Appendix) are unambiguous
						// section names. They routinely appear as the
						// last block on a page with their body flowing
						// onto the next page, where the prose-lookahead
						// finds no following paragraph and rejects the
						// heading. Skip the lookahead for these.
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

			// Last-line heading: pdftotext sometimes emits a section
			// title as the final line of the preceding body paragraph
			// (no blank break in between). Detecting it here means the
			// section_stack is updated *after* the current paragraph
			// is emitted under the previous heading, and the new
			// heading takes effect for subsequent paragraphs. We use
			// the same prose-validation as first-line detection to
			// avoid table-row false positives.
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
// number — Arabic ("2", "3.1") or Roman ("I.", "VIII."). pdftotext's
// default mode emits the number and the section title as two
// paragraphs separated by a blank line; fuseNumberedHeadings stitches
// them back together so DetectHeading can recognise the combined
// "2 Background and Related Work" or "I. INTRODUCTION" form.
var sectionNumber = regexp.MustCompile(`^(?:\d+(?:\.\d+)*\.?|[IVXLCDM]+\.)$`)

// splitParagraphs breaks a single page into paragraph blocks separated
// by one or more blank lines. Lines ending in a hyphen before a
// lowercase continuation are joined without the hyphen (dehyphenation),
// which catches the cases pdftotext leaves intact ("side-\nchannel").
// pdftotext's reading-order mode also drops some intra-word hyphens
// outright ("side-channel" → "sidechannel"); we cannot recover those
// without a dictionary or a layout-aware extractor.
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

// splitOnEmbeddedHeadings looks inside each paragraph for lines that
// DetectHeading recognises and splits the paragraph at those points.
// Journal layouts (Emerald, Elsevier) routinely place section
// headings flush against the surrounding body text with no blank-line
// break, so a single pdftotext paragraph can contain "2.1 Heading\nbody
// of 2.1\nbody continued\n2.2 Other Heading\nbody of 2.2". Without
// this pass, only the first heading would ever be detected.
//
// Each candidate line is gated by DetectHeading itself; numeric or
// table-cell residue ("3.1 0.918") is rejected at the source. The
// length cap is identical to the first/last-line gate in
// ExtractFullText so the same false-positive surface applies.
func splitOnEmbeddedHeadings(paragraphs []string) []string {
	out := make([]string, 0, len(paragraphs))
	for _, p := range paragraphs {
		lines := strings.Split(p, "\n")
		if len(lines) <= 1 {
			out = append(out, p)
			continue
		}
		// Find embedded heading line indices (skip 0 and last —
		// those are handled by the first/last-line gate already).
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
			// Terminal sections — Acknowledgments, References,
			// Appendix, Bibliography, Conclusion — almost never carry
			// a numeric prefix in published papers, so a "17
			// Acknowledgements" pairing is almost always a page number
			// that landed next to the heading. The numeric paragraph
			// is dropped later by dropNumericParagraphs.
			if isTerminalHeadingLine(nextFirst) {
				out = append(out, p)
				continue
			}
			candidate := trimmed + " " + nextFirst
			if _, ok := DetectHeading(candidate); ok {
				// Only fuse when the joined string is itself a heading.
				// Replace the next paragraph's first line with the joined
				// heading so heading detection downstream sees it intact.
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

// collapseSpaces normalises runs of whitespace inside a paragraph to a
// single space. pdftotext -layout emits column-aligning runs of spaces
// that are noise for downstream chunking and embedding.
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

// NOTE: footnote-marker digits are intentionally NOT stripped from the
// body text. The frontend locates a chunk on its page by compressing
// the chunk and the pdf.js text items with the same normalisation and
// requiring a contiguous substring match — deleting a footnote digit
// from the chunk that pdf.js still renders breaks the match for the
// whole chunk. The one-or-two-digit noise is negligible for embedding
// quality; verbatim fidelity is load-bearing for highlighting.

// minProseLookaheadChars is the minimum joined-text length a candidate
// follow-up paragraph must reach before we trust it as evidence of
// prose. Below this we skip and look at the next paragraph: tiny
// fragments like "Comm.\n[kiB]" or "Server\n[s]" pass a word-ratio
// test but are themselves table cells.
const minProseLookaheadChars = 60

// dropNumericParagraphs returns the input list with paragraphs that
// reduce to a single numeric token replaced by a StreamBarrier. Run
// after fuseNumberedHeadings so legitimate section numbers ("3" before
// "Design and Implementation") are preserved as fused headings, while
// leftover page numbers are discarded. The barrier (rather than plain
// removal) records that the dropped token still sits between the
// neighbouring paragraphs on the rendered page.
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

// nextParagraphLooksProse reports whether some paragraph after index
// pi consists of running text. Used to validate orphan single-line
// headings — a real "3 Background" heading is followed by a body
// paragraph; a table cell that happens to read "1 WiFi LTE" is
// followed by more table cells. Short paragraphs are skipped because
// they are themselves often table fragments rather than prose.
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

// looksLikeProse reports whether the joined paragraph body reads like
// running text rather than a table fragment. The check is structural:
// real prose has a high share of alphabetic tokens, while table rows
// degenerate into runs of digits, separators, and one-letter cells. A
// single line of body counts as prose only if it contains a verb-shaped
// word (i.e. a multi-letter alphabetic token), which a "0.07 0.29" row
// will never have.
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
// consecutive letters and no internal digits — a coarse "is this a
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

// dedupeMeta returns the input with duplicate and empty entries removed,
// preserving first-seen order. Comparison is on the trimmed, space-collapsed
// form so equivalent boilerplate captured from multiple passes (edge
// templating, body-recurring, front-matter) does not appear twice.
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
