package rag

import (
	"bytes"
	"encoding/xml"
	"io"
	"math"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ExtractBboxPagesDebug exposes the structured per-page extraction for
// CLI inspection. Intended for the pdfchunk dev tool only.
func ExtractBboxPagesDebug(path string) ([]string, error) {
	pages, _, err := extractBboxPages(path, nil)
	return pages, err
}

// StreamBarrier is a sentinel paragraph inserted between two rendered
// paragraphs that are NOT adjacent in the PDF's text stream — i.e. one
// or more blocks between them were dropped (caption, footnote, figure
// fragment, recurring header) or the reading-order sort moved them
// apart. Downstream, the chunker must never join text across a barrier:
// the frontend highlighter matches a chunk as one contiguous compressed
// substring of the page's pdf.js text items, and any intervening
// dropped text breaks the match for the entire chunk.
const StreamBarrier = "\x1d"

// extractBboxPages runs `pdftotext -bbox-layout path -` and reconstructs
// the document into one clean reading-order text per page.
//
// The default pdftotext mode interleaves a 2-column layout into a single
// text stream that does not match logical reading order whenever a page
// holds figures, listings, footnotes, or column-break sentences. We
// switch to the bbox mode (per-word bounding boxes in XHTML) and:
//
//  1. Drop blocks that are captions ("Figure N.", "Listing N.", ...),
//     figure/listing/table fragments, footnotes, or rotated running
//     titles. These never carry retrieval signal and routinely break
//     the body text when pdftotext linearises them in stream order.
//  2. Cluster the remaining blocks into columns by xMin and read them
//     left-to-right, top-to-bottom. This recovers the natural sentence
//     flow across column breaks (e.g. column 1 ending "...the SGX
//     threat" and column 2 starting "model.").
//  3. Fuse a paragraph with the next when the previous ends mid-sentence
//     (lowercase tail or trailing hyphen) and the next starts in
//     lowercase. The check fires across column and page boundaries, so
//     a body paragraph interrupted by a figure on the page boundary is
//     reassembled in the output stream.
//
// The output is fed to the same boilerplate / heading / chunker pipeline
// as before. The second return collects the recurring header/footer
// blocks stripped by stripRecurringEdgeBlocks, for the caller's
// document-metadata entry.
func extractBboxPages(path string, onPage func(pages int)) ([]string, []string, error) {
	var watch io.Writer
	if onPage != nil {
		watch = &pageCounter{onPage: onPage}
	}
	raw, err := runPdftotextWatched(path, watch, "-bbox-layout")
	if err != nil {
		return nil, nil, err
	}
	pages, err := parseBboxLayout(raw)
	if err != nil {
		return nil, nil, err
	}
	meta := stripRecurringEdgeBlocks(pages)
	out := make([]string, len(pages))
	for i, p := range pages {
		out[i], _ = renderBboxPage(p)
	}
	// Cross-page paragraph fusion was removed: chunks are attributed to a
	// single page, so a paragraph fused across pages produces a chunk whose
	// text contains material the frontend cannot find on the chunk's page
	// (the verbatim-quote highlighter searches a single page's textContent).
	// Leaving the paragraph split at the page boundary trades a small loss
	// of intra-sentence context for reliable per-page highlighting.
	return out, meta, nil
}

// Edge-band geometry and recurrence thresholds for block-level
// header/footer stripping. A block counts as an edge block when it lies
// entirely inside the top edgeBandTopFrac or below edgeBandBotFrac of
// the page height. The line-based stripBoilerplate pass cannot catch a
// right-aligned running header in a two-column layout (the column sort
// places it mid-page in the rendered text, far outside the top-lines
// window) nor a header that paragraph fusion glues onto body text — so
// recurring blocks are removed here, before sorting and fusion.
const (
	edgeBandTopFrac           = 0.10
	edgeBandBotFrac           = 0.90
	recurringBlockMinPages    = 3
	recurringBlockMinFraction = 0.3
)

// stripRecurringEdgeBlocks removes blocks in the page's top/bottom edge
// bands whose digit-masked text template recurs on enough pages, and
// returns one sample text per removed template. Templates are compared
// with the same template() normalisation as the line-based pass, so
// "Computer Science Review 49 (2023) 100567" collapses across pages.
func stripRecurringEdgeBlocks(pages []bbPage) []string {
	if len(pages) < recurringBlockMinPages {
		return nil
	}
	type tmplInfo struct {
		pages  map[int]bool
		sample string
	}
	infos := map[string]*tmplInfo{}
	for pi := range pages {
		p := &pages[pi]
		if p.Height <= 0 {
			continue
		}
		for _, b := range p.Blocks {
			if !isEdgeBandBlock(b, p.Height) {
				continue
			}
			txt := blockPlainText(b)
			t := template(txt)
			if t == "" {
				continue
			}
			info := infos[t]
			if info == nil {
				info = &tmplInfo{pages: map[int]bool{}, sample: txt}
				infos[t] = info
			}
			info.pages[pi] = true
		}
	}
	threshold := int(float64(len(pages)) * recurringBlockMinFraction)
	if threshold < recurringBlockMinPages {
		threshold = recurringBlockMinPages
	}
	drop := map[string]bool{}
	var meta []string
	for t, info := range infos {
		if len(info.pages) >= threshold {
			drop[t] = true
			meta = append(meta, collapseSpaces(info.sample))
		}
	}
	if len(drop) == 0 {
		return nil
	}
	for pi := range pages {
		p := &pages[pi]
		kept := make([]bbBlock, 0, len(p.Blocks))
		for _, b := range p.Blocks {
			if isEdgeBandBlock(b, p.Height) && drop[template(blockPlainText(b))] {
				continue
			}
			kept = append(kept, b)
		}
		p.Blocks = kept
	}
	return meta
}

// isEdgeBandBlock reports whether the block lies entirely within the
// page's top or bottom edge band.
func isEdgeBandBlock(b bbBlock, pageH float64) bool {
	return b.YMax < pageH*edgeBandTopFrac || b.YMin > pageH*edgeBandBotFrac
}

// blockPlainText returns the block's full text with lines joined by a
// single space, without superscript filtering. Used for template
// comparison in stripRecurringEdgeBlocks.
func blockPlainText(b bbBlock) string {
	parts := make([]string, 0, len(b.Lines))
	for _, l := range b.Lines {
		parts = append(parts, renderBlockLine(l))
	}
	return strings.Join(parts, " ")
}

// renderedLine is a single line of body text after superscript-marker
// stripping, paired with the source line's yMax for downstream
// paragraph-break detection (the baseline-to-baseline gap is the only
// signal we have for in-block paragraph splits).
type renderedLine struct {
	text string
	yMax float64
}

// bbWord, bbLine, bbBlock, bbPage mirror pdftotext's -bbox-layout XHTML
// schema. We keep only the fields we use; chardata is the literal word.
type bbWord struct {
	XMin, YMin, XMax, YMax float64
	Text                   string
}

type bbLine struct {
	XMin, YMin, XMax, YMax float64
	Words                  []bbWord
}

type bbBlock struct {
	XMin, YMin, XMax, YMax float64
	Lines                  []bbLine
}

type bbPage struct {
	Width, Height float64
	Blocks        []bbBlock
}

// parseBboxLayout consumes the XHTML stream and returns one bbPage per
// <page> element. The XML decoder is lenient (HTML entities, autoclose)
// because pdftotext's output declares an XHTML 1.0 doctype but otherwise
// behaves like loose HTML.
func parseBboxLayout(xhtml string) ([]bbPage, error) {
	xhtml = stripInvalidXMLChars(xhtml)
	dec := xml.NewDecoder(strings.NewReader(xhtml))
	dec.Strict = false
	dec.AutoClose = xml.HTMLAutoClose
	dec.Entity = xml.HTMLEntity

	type rawWord struct {
		XMin float64 `xml:"xMin,attr"`
		YMin float64 `xml:"yMin,attr"`
		XMax float64 `xml:"xMax,attr"`
		YMax float64 `xml:"yMax,attr"`
		Text string  `xml:",chardata"`
	}
	type rawLine struct {
		XMin  float64   `xml:"xMin,attr"`
		YMin  float64   `xml:"yMin,attr"`
		XMax  float64   `xml:"xMax,attr"`
		YMax  float64   `xml:"yMax,attr"`
		Words []rawWord `xml:"word"`
	}
	type rawBlock struct {
		XMin  float64   `xml:"xMin,attr"`
		YMin  float64   `xml:"yMin,attr"`
		XMax  float64   `xml:"xMax,attr"`
		YMax  float64   `xml:"yMax,attr"`
		Lines []rawLine `xml:"line"`
	}
	type rawFlow struct {
		Blocks []rawBlock `xml:"block"`
	}
	type rawPage struct {
		Width  float64   `xml:"width,attr"`
		Height float64   `xml:"height,attr"`
		Flows  []rawFlow `xml:"flow"`
	}

	var pages []bbPage
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		if se.Name.Local != "page" {
			continue
		}
		var rp rawPage
		if err := dec.DecodeElement(&rp, &se); err != nil {
			return nil, err
		}
		p := bbPage{Width: rp.Width, Height: rp.Height}
		for _, f := range rp.Flows {
			for _, b := range f.Blocks {
				blk := bbBlock{XMin: b.XMin, YMin: b.YMin, XMax: b.XMax, YMax: b.YMax}
				for _, l := range b.Lines {
					line := bbLine{XMin: l.XMin, YMin: l.YMin, XMax: l.XMax, YMax: l.YMax}
					for _, w := range l.Words {
						txt := strings.TrimSpace(w.Text)
						if txt == "" {
							continue
						}
						line.Words = append(line.Words, bbWord{
							XMin: w.XMin, YMin: w.YMin, XMax: w.XMax, YMax: w.YMax,
							Text: txt,
						})
					}
					if len(line.Words) > 0 {
						blk.Lines = append(blk.Lines, line)
					}
				}
				if len(blk.Lines) > 0 {
					p.Blocks = append(p.Blocks, blk)
				}
			}
		}
		pages = append(pages, p)
	}
	return pages, nil
}

// stripInvalidXMLChars drops bytes that are illegal in XML 1.0 — the C0
// control range except tab, LF, and CR. pdftotext's -bbox-layout
// occasionally embeds raw glyph codes (U+000F, U+0013, U+001F, etc.)
// inside <word> chardata when a PDF uses unusual font encodings, and
// Go's XML parser refuses the whole stream on the first such byte. The
// glyphs carry no useful text content, so dropping them lets us parse
// the remainder of the document. We strip in-place over the byte
// stream because all illegal codes are single bytes (≤ 0x1F), so this
// cannot split a multi-byte UTF-8 sequence.
func stripInvalidXMLChars(s string) string {
	hasInvalid := false
	for i := 0; i < len(s); i++ {
		b := s[i]
		if b < 0x20 && b != '\t' && b != '\n' && b != '\r' {
			hasInvalid = true
			break
		}
	}
	if !hasInvalid {
		return s
	}
	buf := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		b := s[i]
		if b < 0x20 && b != '\t' && b != '\n' && b != '\r' {
			continue
		}
		buf = append(buf, b)
	}
	return string(buf)
}

// captionPrefix matches the leading tokens of figure/listing/table/algorithm
// captions. Caption blocks are dropped wholesale — they rarely answer a
// question on their own and they routinely sit between two halves of a
// body paragraph in the linear pdftotext output.
var captionPrefix = regexp.MustCompile(`(?i)^(figure|fig\.?|table|tbl\.?|listing|algorithm|algo\.?|alg\.?)\s*\d`)

// renderBboxPage filters the page's blocks (captions, fragments,
// footnotes, rotated text) and emits the kept blocks as paragraphs in
// reading order. It returns (text, openTail): openTail is the final
// paragraph when it ends mid-sentence (no terminal punctuation, no
// hyphen, lowercase tail), so callers can fuse it with the first
// paragraph of the following page.
func renderBboxPage(p bbPage) (string, string) {
	if len(p.Blocks) == 0 {
		return "", ""
	}
	medianLineHeight := pageMedianLineHeight(p.Blocks)
	columnWidth, columnCenters := pageColumns(p)

	// Two-stage filter. First, mark always-drop blocks (captions, footnotes,
	// rotated running titles, multi-line fragmented blocks like listings,
	// blocks that contain figure-label single-character tokens). Then mark
	// "narrow" candidate blocks; drop them only when they cluster with
	// other narrow blocks (a real figure region) and keep them when
	// isolated — that protects column-break continuation blocks like a
	// 6-character "model." that sits alone at the top of a column.
	cands := make([]bbCand, 0, len(p.Blocks))
	for bi, b := range p.Blocks {
		if isCaptionBlock(b) || isRotatedBlock(b) || isFootnoteBlock(b, medianLineHeight, p.Height) {
			continue
		}
		if isPageNumberBlock(b) {
			continue
		}
		if isAffiliationBlock(b) {
			continue
		}
		if isFragmentedMultiline(b) {
			continue
		}
		// Narrow + multi-line block — always a listing, table, or code
		// snippet. Real body paragraphs span the full column width;
		// real continuations ("model.", "process") are always single-line.
		if isNarrowBlock(b, columnWidth) && len(b.Lines) >= 2 {
			continue
		}
		narrow := isNarrowBlock(b, columnWidth) || isStubBlock(b)
		// A narrow single-line block whose text parses as a section
		// heading is almost certainly a real heading — "REFERENCES",
		// "CONFLICT OF INTEREST", "Acknowledgments" — not a figure
		// fragment. Exempt it from narrow-clustering so it survives
		// even when other narrow blocks share its y-band (e.g. an
		// adjacent column's reference-list anchor or page-edge footer
		// stub). Without this, the section is silently misattributed
		// to the previous heading and the chunker's reference-drop
		// pass cannot fire.
		if narrow && len(b.Lines) == 1 {
			if _, ok := DetectHeading(strings.TrimSpace(renderBlockLine(b.Lines[0]))); ok {
				narrow = false
			}
		}
		cands = append(cands, bbCand{
			blk:    b,
			orig:   bi,
			col:    nearestColumn(b.XMin, columnCenters),
			narrow: narrow,
		})
	}
	clusterNarrowBlocks(cands)
	// Blocks above the top of the column grid form the page's banner —
	// the title, author and affiliation lines of page 1 — and read
	// across the page, top to bottom, before any column. Sorting them by
	// column instead splits a single visual line of authors between the
	// two columns and drops the centred "Abstract" heading into the
	// middle of the left column, far from the abstract it labels.
	cutoff := bannerCutoff(cands)
	type kept struct {
		blk    bbBlock
		orig   int
		col    int
		yOrder float64
	}
	var keep []kept
	for _, c := range cands {
		if c.narrow && c.clustered {
			continue
		}
		col := c.col
		if c.blk.YMax <= cutoff {
			col = bannerColumn
		}
		keep = append(keep, kept{blk: c.blk, orig: c.orig, col: col, yOrder: c.blk.YMin})
	}
	sameLine := medianLineHeight * 0.5
	sort.SliceStable(keep, func(i, j int) bool {
		if keep[i].col != keep[j].col {
			return keep[i].col < keep[j].col
		}
		if keep[i].col == bannerColumn {
			// Banner blocks side by side on one visual line (two halves
			// of an author list) read left to right.
			if math.Abs(keep[i].yOrder-keep[j].yOrder) > sameLine {
				return keep[i].yOrder < keep[j].yOrder
			}
			return keep[i].blk.XMin < keep[j].blk.XMin
		}
		return keep[i].yOrder < keep[j].yOrder
	})

	// Emit paragraphs in reading order. A StreamBarrier is inserted
	// between two kept blocks that are not consecutive in the source
	// block order — either something between them was dropped, or the
	// column sort reordered them. Text on the two sides of a barrier is
	// not contiguous in the page's pdf.js text stream, so downstream
	// merging/fusing across it would produce chunks the frontend cannot
	// highlight.
	paragraphs := make([]string, 0, len(keep))
	prevOrig := -1
	for _, k := range keep {
		if prevOrig >= 0 && k.orig != prevOrig+1 {
			paragraphs = append(paragraphs, StreamBarrier)
		}
		prevOrig = k.orig
		texts := renderBlock(k.blk)
		for _, text := range texts {
			if text == "" {
				continue
			}
			// Fuse with previous paragraph if the join looks mid-sentence.
			// Never fuse across a barrier: the dropped text between the
			// two blocks sits between them on the rendered page.
			if n := len(paragraphs); n > 0 && paragraphs[n-1] != StreamBarrier && shouldFuse(paragraphs[n-1], text) {
				paragraphs[n-1] = joinAcrossBreak(paragraphs[n-1], text)
				continue
			}
			paragraphs = append(paragraphs, text)
		}
	}

	if len(paragraphs) == 0 {
		return "", ""
	}
	openTail := ""
	last := paragraphs[len(paragraphs)-1]
	if endsMidSentence(last) {
		openTail = last
	}
	return strings.Join(paragraphs, "\n\n"), openTail
}

// renderBlock joins a block's lines into one or more paragraph strings,
// with one line per source line inside each paragraph. Line breaks are
// preserved (no spaces inserted) so the downstream splitOnEmbeddedHeadings
// pass can detect a section heading that pdftotext placed mid-block.
// Trailing-hyphen dehyphenation runs at line boundaries before the next
// line is appended, mirroring the legacy joinParagraphLines.
//
// A single pdftotext block can contain several visual paragraphs when
// the document signals paragraph breaks with extra leading rather than
// a structural separator (common in IEEE-style two-column papers, where
// run-in lead-ins like "Requirements.", "Offline Phase.", "Attack Flow."
// open a new paragraph with no first-line indent). We split at lines
// whose baseline-to-baseline gap exceeds the block's typical line
// spacing by paragraphGapEpsilon — the minimum extra leading we have
// observed at real paragraph breaks (~0.3pt above the body gap).
func renderBlock(b bbBlock) []string {
	var lines []renderedLine
	for _, l := range b.Lines {
		// Superscript footnote markers are kept: they are part of the
		// page's pdf.js text stream, and the frontend's verbatim
		// substring matcher fails on the whole chunk if the backend
		// deletes a digit the renderer still emits.
		var parts []string
		for _, w := range l.Words {
			parts = append(parts, w.Text)
		}
		ln := strings.TrimSpace(strings.Join(parts, " "))
		if ln != "" {
			lines = append(lines, renderedLine{text: ln, yMax: l.YMax})
		}
	}
	if len(lines) == 0 {
		return nil
	}

	breaks := paragraphBreakLines(lines)
	var paragraphs []string
	start := 0
	flush := func(end int) {
		if end <= start {
			return
		}
		seg := make([]string, 0, end-start)
		for _, rl := range lines[start:end] {
			seg = append(seg, rl.text)
		}
		if p := joinBlockLines(seg); p != "" {
			paragraphs = append(paragraphs, p)
		}
	}
	for _, br := range breaks {
		flush(br)
		start = br
	}
	flush(len(lines))
	return paragraphs
}

// renderBlockLine returns the joined word text of a single bbLine,
// without superscript filtering. Used by renderBboxPage when it needs
// to peek at a block's text to gate filtering decisions (e.g. heading
// recognition for a stub block) before committing to renderBlock.
func renderBlockLine(l bbLine) string {
	parts := make([]string, 0, len(l.Words))
	for _, w := range l.Words {
		parts = append(parts, w.Text)
	}
	return strings.Join(parts, " ")
}

// joinBlockLines joins lines from one paragraph with literal "\n",
// applying trailing-hyphen dehyphenation across line breaks.
func joinBlockLines(lines []string) string {
	if len(lines) == 0 {
		return ""
	}
	var sb strings.Builder
	for i, ln := range lines {
		if i == 0 {
			sb.WriteString(ln)
			continue
		}
		prev := lines[i-1]
		if strings.HasSuffix(prev, "-") {
			next := strings.TrimLeft(ln, " \t")
			if len(next) > 0 && unicode.IsLower([]rune(next)[0]) {
				cur := sb.String()
				cur = strings.TrimRight(cur, " \t")
				cur = strings.TrimSuffix(cur, "-")
				sb.Reset()
				sb.WriteString(cur)
				sb.WriteString(next)
				continue
			}
		}
		sb.WriteByte('\n')
		sb.WriteString(ln)
	}
	return strings.TrimSpace(sb.String())
}

// paragraphGapEpsilon is the minimum baseline-to-baseline excess (in
// PDF points) above the block's typical line gap that we treat as a
// paragraph break. Empirically, IEEE two-column papers signal an
// in-block paragraph break with an extra ~0.3pt of leading; some
// layouts use a half-line space (~3pt extra). 0.25pt comfortably
// catches the tight case without flagging body lines whose yMax wobbles
// by ~0.1pt due to ascender/descender variation.
const paragraphGapEpsilon = 0.25

// paragraphBreakLines returns the line indices at which a new
// paragraph starts inside a block, based on baseline-to-baseline gap
// outliers. Indices are in the half-open range [1, len(lines)). The
// first line is never a "break" (it is the start of the first
// paragraph by definition).
func paragraphBreakLines(lines []renderedLine) []int {
	if len(lines) < 3 {
		return nil
	}
	gaps := make([]float64, len(lines)-1)
	for i := 1; i < len(lines); i++ {
		gaps[i-1] = lines[i].yMax - lines[i-1].yMax
	}
	sorted := append([]float64(nil), gaps...)
	sort.Float64s(sorted)
	median := sorted[len(sorted)/2]
	threshold := median + paragraphGapEpsilon
	var breaks []int
	for i, g := range gaps {
		if g > threshold {
			breaks = append(breaks, i+1)
		}
	}
	return breaks
}

// pageMedianLineHeight returns the median y-extent across all lines on
// the page. Used as the body font baseline for footnote detection.
func pageMedianLineHeight(blocks []bbBlock) float64 {
	heights := make([]float64, 0, 256)
	for _, b := range blocks {
		for _, l := range b.Lines {
			h := l.YMax - l.YMin
			if h > 0 {
				heights = append(heights, h)
			}
		}
	}
	if len(heights) == 0 {
		return 0
	}
	sort.Float64s(heights)
	return heights[len(heights)/2]
}

// pageColumns clusters block xMin values into 1, 2, or 3 columns and
// returns the dominant column width and the cluster centers. Academic
// papers are almost always 1- or 2-column; we cap at 3 to avoid being
// misled by figure-fragment xMins.
func pageColumns(p bbPage) (float64, []float64) {
	if len(p.Blocks) == 0 {
		return 0, nil
	}
	// Use the maximum xMax across body-width blocks as the upper edge.
	// Width per block = xMax - xMin.
	widths := make([]float64, 0, len(p.Blocks))
	for _, b := range p.Blocks {
		widths = append(widths, b.XMax-b.XMin)
	}
	sort.Float64s(widths)
	// Approximate column width = 75th percentile width. The widest
	// blocks are typically full-column body or full-page figures; the
	// 75th percentile sits in the body band.
	colWidth := widths[3*len(widths)/4]
	if colWidth <= 0 {
		colWidth = p.Width / 2
	}

	// Only flowing (multi-line) blocks vote on where the columns are. A
	// centred single-line element of the title block — an author line, a
	// centred "Abstract" heading — sits between the two body columns, and
	// letting it seed a center invents a phantom middle column that
	// swallows the whole title block and scrambles page 1. Pages without
	// flowing blocks (a full-page figure, a table) fall back to voting
	// with everything.
	voters := make([]bbBlock, 0, len(p.Blocks))
	for _, b := range p.Blocks {
		if len(b.Lines) >= 2 {
			voters = append(voters, b)
		}
	}
	if len(voters) < 2 {
		voters = p.Blocks
	}

	// Histogram of xMin values rounded to 5pt buckets, weighted by
	// block area so figures of tiny fragments don't dominate.
	type bucket struct {
		x      float64
		weight float64
	}
	buckets := map[int]*bucket{}
	for _, b := range voters {
		w := (b.XMax - b.XMin) * (b.YMax - b.YMin)
		if w <= 0 {
			continue
		}
		key := int(math.Round(b.XMin / 5))
		if cur, ok := buckets[key]; ok {
			cur.x = (cur.x*cur.weight + b.XMin*w) / (cur.weight + w)
			cur.weight += w
		} else {
			buckets[key] = &bucket{x: b.XMin, weight: w}
		}
	}
	bs := make([]bucket, 0, len(buckets))
	for _, v := range buckets {
		bs = append(bs, *v)
	}
	sort.Slice(bs, func(i, j int) bool { return bs[i].weight > bs[j].weight })

	// Pick top centers, requiring a minimum spacing of colWidth/2 so we
	// don't classify "xMin = 54" and "xMin = 56" as separate columns.
	var centers []float64
	minGap := colWidth * 0.5
	for _, b := range bs {
		ok := true
		for _, c := range centers {
			if math.Abs(c-b.x) < minGap {
				ok = false
				break
			}
		}
		if ok {
			centers = append(centers, b.x)
			if len(centers) >= 3 {
				break
			}
		}
	}
	sort.Float64s(centers)
	return colWidth, centers
}

// bannerColumn is the pseudo-column of blocks that sit above the page's
// column grid; it sorts before every real column.
const bannerColumn = -1

// bannerCutoff returns the y below which the column grid begins: the top
// of the highest flowing block that is not in the leftmost column. Every
// block entirely above it spans or straddles the columns (title, authors,
// affiliations) and is read in visual order instead of column order.
//
// It returns 0 — disabling the banner band — for a single-column page,
// where column order and visual order already agree, and for a page whose
// non-leftmost columns hold no flowing text.
func bannerCutoff(cands []bbCand) float64 {
	top := math.Inf(1)
	for _, c := range cands {
		if c.col == 0 || len(c.blk.Lines) < 2 {
			continue
		}
		if c.blk.YMin < top {
			top = c.blk.YMin
		}
	}
	if math.IsInf(top, 1) {
		return 0
	}
	return top
}

// nearestColumn returns the index of the column center closest to x.
func nearestColumn(x float64, centers []float64) int {
	if len(centers) == 0 {
		return 0
	}
	best := 0
	bestD := math.Abs(x - centers[0])
	for i, c := range centers[1:] {
		d := math.Abs(x - c)
		if d < bestD {
			best = i + 1
			bestD = d
		}
	}
	return best
}

// isCaptionBlock reports whether the block's first line opens with a
// caption tag (Figure N., Listing N., Table N., Algorithm N.).
func isCaptionBlock(b bbBlock) bool {
	if len(b.Lines) == 0 || len(b.Lines[0].Words) == 0 {
		return false
	}
	var head []string
	for i, w := range b.Lines[0].Words {
		if i >= 3 {
			break
		}
		head = append(head, w.Text)
	}
	first := strings.Join(head, " ")
	return captionPrefix.MatchString(first)
}

// isRotatedBlock reports whether the block looks like a rotated running
// title — narrow and tall (height > 3× width), or a single line whose
// width is dwarfed by its height. arXiv stamps and journal page-edge
// running titles are emitted this way.
func isRotatedBlock(b bbBlock) bool {
	w := b.XMax - b.XMin
	h := b.YMax - b.YMin
	if w <= 0 || h <= 0 {
		return false
	}
	return h > 3*w
}

// isFootnoteBlock reports whether the block sits in the bottom band of
// the page with a font noticeably smaller than the body's median.
// Footnotes interrupt body sentences when pdftotext linearises pages,
// so dropping them outright keeps body paragraphs intact.
func isFootnoteBlock(b bbBlock, medianLineH, pageH float64) bool {
	if pageH <= 0 || medianLineH <= 0 {
		return false
	}
	if b.YMin < pageH*0.65 {
		return false
	}
	// Median line height of this block.
	lh := make([]float64, 0, len(b.Lines))
	for _, l := range b.Lines {
		if d := l.YMax - l.YMin; d > 0 {
			lh = append(lh, d)
		}
	}
	if len(lh) == 0 {
		return false
	}
	sort.Float64s(lh)
	blockMedian := lh[len(lh)/2]
	return blockMedian < medianLineH*0.88
}

// isPageNumberBlock reports whether the block holds nothing but a
// short numeric token — a standalone page number that pdftotext
// emits as its own block. Dropping it before paragraph emission keeps
// the trailing paragraph clean of stray page-number noise.
func isPageNumberBlock(b bbBlock) bool {
	if len(b.Lines) != 1 || len(b.Lines[0].Words) != 1 {
		return false
	}
	t := strings.TrimRight(b.Lines[0].Words[0].Text, ".")
	if t == "" {
		return false
	}
	for _, r := range t {
		if !unicode.IsDigit(r) {
			return false
		}
	}
	return true
}

// emailWordPattern matches a word that looks like an email address.
// Used by isAffiliationBlock to identify author-affiliation blocks.
var emailWordPattern = regexp.MustCompile(`^[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}$`)

// isAffiliationBlock reports whether the block looks like an author
// affiliation panel — a short stack of short lines containing at least
// one email-shaped token. These blocks appear above the abstract in
// academic papers and, because they share a column with the body text,
// get sorted into the body's reading order by renderBboxPage. Without
// dropping them, a column-break fuse rule then glues the affiliation
// lines ("yval@cs.adelaide.edu.au") onto the start of an unrelated body
// paragraph ("have now become a threat ..."), producing a chunk whose
// text cannot be found verbatim on the rendered page — and so cannot be
// highlighted by the frontend. Email + short-line shape is tight enough
// that body paragraphs that happen to mention an email survive.
func isAffiliationBlock(b bbBlock) bool {
	if len(b.Lines) == 0 || len(b.Lines) > 4 {
		return false
	}
	hasEmail := false
	totalWords := 0
	nonEmpty := 0
	for _, l := range b.Lines {
		if len(l.Words) == 0 {
			continue
		}
		nonEmpty++
		totalWords += len(l.Words)
		if len(l.Words) > 6 {
			return false
		}
		for _, w := range l.Words {
			t := strings.TrimRight(w.Text, ".,;")
			if emailWordPattern.MatchString(t) {
				hasEmail = true
			}
		}
	}
	if !hasEmail || nonEmpty == 0 {
		return false
	}
	avg := float64(totalWords) / float64(nonEmpty)
	return avg <= 4.5
}

// isStubBlock reports whether the block is a tiny single-line block
// holding a one- or two-token fragment: figure-interior labels like
// "x", "i", "Mitig.", "ins", or column-break continuations like
// "model.". Either way, it counts as a "narrow" candidate for the
// figure-region cluster pass — clustered tokens are dropped together,
// isolated continuations survive and get fused into adjacent paragraphs.
func isStubBlock(b bbBlock) bool {
	if len(b.Lines) != 1 {
		return false
	}
	if len(b.Lines[0].Words) > 2 {
		return false
	}
	return true
}

// isFragmentedMultiline reports whether a block has multiple lines, each
// of which is short and made of short words. Captures code-listing
// blocks and dense table-cell blocks.
func isFragmentedMultiline(b bbBlock) bool {
	if len(b.Lines) < 2 {
		return false
	}
	totalLines := 0
	shortLines := 0
	wordCount := 0
	shortWords := 0
	for _, l := range b.Lines {
		if len(l.Words) == 0 {
			continue
		}
		totalLines++
		if len(l.Words) <= 3 {
			shortLines++
		}
		for _, w := range l.Words {
			wordCount++
			if len([]rune(w.Text)) < 5 {
				shortWords++
			}
		}
	}
	if totalLines < 2 {
		return false
	}
	return 5*shortLines >= 4*totalLines && 5*shortWords >= 3*wordCount
}

// isNarrowBlock reports whether a block is significantly narrower than
// the page's dominant column width. Used as the candidate criterion for
// figure-region clustering.
func isNarrowBlock(b bbBlock, colWidth float64) bool {
	if colWidth <= 0 {
		return false
	}
	return (b.XMax - b.XMin) < 0.6*colWidth
}

// bbCand is a per-block decision record used while filtering a page:
// the block, its assigned column index, whether it is narrow, and
// whether the figure-region clustering pass marked it for drop.
type bbCand struct {
	blk       bbBlock
	orig      int // index into the page's original block order
	col       int
	narrow    bool
	clustered bool
}

// clusterNarrowBlocks marks a candidate as clustered when at least two
// other narrow candidates lie within figureClusterRadius vertical points
// of it. A real figure region produces many narrow blocks within a tight
// y-band; an isolated continuation block (e.g. "model." at the top of a
// column) has no narrow neighbours and stays unflagged.
func clusterNarrowBlocks(cands []bbCand) {
	const figureClusterRadius = 60.0
	for i := range cands {
		if !cands[i].narrow {
			continue
		}
		neighbours := 0
		yi := (cands[i].blk.YMin + cands[i].blk.YMax) / 2
		for j := range cands {
			if i == j || !cands[j].narrow {
				continue
			}
			yj := (cands[j].blk.YMin + cands[j].blk.YMax) / 2
			if math.Abs(yi-yj) <= figureClusterRadius {
				neighbours++
				if neighbours >= 2 {
					break
				}
			}
		}
		if neighbours >= 2 {
			cands[i].clustered = true
		}
	}
}

// shouldFuse reports whether two adjacent paragraphs should be joined
// into one. Triggered when the previous paragraph ends mid-sentence
// (lowercase tail or trailing hyphen) AND the next starts with a
// lowercase letter. Headings (which start with a digit or capital) are
// never absorbed by this rule.
//
// An additional guard rejects short fragments that contain no internal
// period — the shape of a recurring page-top author banner ("Luca
// Wilke, Jan Wichelmann, Anja Rabich and Thomas Eisenbarth"). Without
// it, such banners end on a lowercase letter and a body paragraph
// starting lowercase ("can be used to leak ...") gets glued to the
// banner, producing a chunk whose opening text cannot be located on the
// rendered page. Real body paragraphs that end mid-sentence always
// carry at least one earlier sentence terminator, so the period check
// is a reliable discriminator.
func shouldFuse(prev, next string) bool {
	if prev == "" || next == "" {
		return false
	}
	if !endsMidSentence(prev) {
		return false
	}
	r := firstRune(next)
	if r == 0 {
		return false
	}
	if !unicode.IsLower(r) {
		return false
	}
	// Reject short, period-free prev fragments (running-title banners).
	// A trailing hyphen overrides the check: it is an unambiguous
	// hyphenation continuation marker that we want to repair.
	if !strings.HasSuffix(strings.TrimRight(prev, " \t\n"), "-") {
		if !strings.Contains(prev, ".") && utf8.RuneCountInString(prev) < 200 {
			return false
		}
	}
	return true
}

// endsMidSentence reports whether s looks like an unterminated sentence
// — last non-space rune is a lowercase letter or a trailing hyphen.
// Quotation marks and brackets that follow a sentence-final terminator
// are treated as terminators ("...end.\"").
func endsMidSentence(s string) bool {
	t := strings.TrimRight(s, " \t\n)\"'’”")
	if t == "" {
		return false
	}
	r := lastRune(t)
	if r == '-' {
		return true
	}
	return unicode.IsLower(r)
}

// joinAcrossBreak concatenates two paragraphs that were split across a
// column or page boundary. If the previous paragraph ends with a hyphen
// followed by a lowercase continuation, the hyphen is dropped; otherwise
// the two halves are joined with a single space.
func joinAcrossBreak(prev, next string) string {
	prevTrim := strings.TrimRight(prev, " \t")
	if strings.HasSuffix(prevTrim, "-") {
		nextTrim := strings.TrimLeft(next, " \t")
		if r := firstRune(nextTrim); r != 0 && unicode.IsLower(r) {
			return strings.TrimSuffix(prevTrim, "-") + nextTrim
		}
	}
	return prevTrim + " " + strings.TrimLeft(next, " \t")
}

func firstRune(s string) rune {
	for _, r := range s {
		return r
	}
	return 0
}

func lastRune(s string) rune {
	var r rune
	for _, c := range s {
		r = c
	}
	return r
}

// pageOpenTag starts each page of pdftotext's -bbox-layout output.
var pageOpenTag = []byte("<page ")

// pageCounter counts the pages in pdftotext -bbox-layout output as it
// streams past, calling onPage with the running count whenever it grows.
// A tag split across two writes is caught by carrying the tail of each
// write over to the next.
type pageCounter struct {
	onPage func(pages int)
	pages  int
	carry  []byte
}

func (c *pageCounter) Write(p []byte) (int, error) {
	buf := append(c.carry, p...)
	n := bytes.Count(buf, pageOpenTag)
	// Keep just enough of the tail to complete a tag cut off at the end,
	// and never a whole tag, which would be counted twice.
	keep := len(pageOpenTag) - 1
	if keep > len(buf) {
		keep = len(buf)
	}
	tail := buf[len(buf)-keep:]
	if i := bytes.LastIndex(buf, pageOpenTag); i >= 0 && i+len(pageOpenTag) > len(buf)-keep {
		tail = buf[i+len(pageOpenTag):]
	}
	c.carry = append(c.carry[:0:0], tail...)
	if n > 0 {
		c.pages += n
		c.onPage(c.pages)
	}
	return len(p), nil
}
