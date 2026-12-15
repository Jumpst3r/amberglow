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

// ExtractBboxPagesDebug exposes the per-page extraction for the pdfchunk
// dev tool.
func ExtractBboxPagesDebug(path string) ([]string, error) {
	pages, _, err := extractBboxPages(path, nil)
	return pages, err
}

// StreamBarrier is a sentinel paragraph between two rendered paragraphs that
// are not adjacent in the PDF's text stream (a block between them was dropped
// or the reading-order sort moved them apart). The chunker must never join
// text across it: the frontend highlights a chunk as one contiguous substring
// of the page's pdf.js text, and the dropped text in between breaks the match.
const StreamBarrier = "\x1d"

// extractBboxPages runs `pdftotext -bbox-layout path -` and reconstructs
// one reading-order text per page. pdftotext's default mode does not follow
// reading order on pages with figures, listings, footnotes or column-break
// sentences, so from the per-word bounding boxes it:
//
//  1. Drops captions, figure/listing/table fragments, footnotes and rotated
//     running titles, which carry no retrieval signal and break body text.
//  2. Clusters the remaining blocks into columns by xMin and reads them
//     left-to-right, top-to-bottom, so a sentence continues across a column
//     break (column 1 ending "...the threat", column 2 starting "model.").
//  3. Fuses a paragraph with the next when the previous ends mid-sentence
//     and the next starts in lowercase, within a page.
//
// The second return holds the recurring header/footer blocks removed by
// stripRecurringEdgeBlocks, for the document-metadata entry.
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
	// Paragraphs are not fused across pages: a chunk belongs to one page,
	// and the highlighter searches only that page's text.
	return out, meta, nil
}

// Edge-band geometry and recurrence thresholds for block-level
// header/footer stripping. A block is an edge block when it lies entirely
// above edgeBandTopFrac or below edgeBandBotFrac of the page height. This
// runs before sorting and fusion because the line-based stripBoilerplate
// pass misses a right-aligned running header that the column sort places
// mid-page, and one that fusion glues onto body text.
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

// blockPlainText returns the block's text with lines joined by a space.
func blockPlainText(b bbBlock) string {
	parts := make([]string, 0, len(b.Lines))
	for _, l := range b.Lines {
		parts = append(parts, renderBlockLine(l))
	}
	return strings.Join(parts, " ")
}

// renderedLine is a line of body text with its source line's yMax; the
// baseline-to-baseline gap is the only signal for in-block paragraph breaks.
type renderedLine struct {
	text string
	yMax float64
}

// bbWord, bbLine, bbBlock, bbPage mirror the fields used from pdftotext's
// -bbox-layout XHTML.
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

// parseBboxLayout returns one bbPage per <page> element. The decoder is
// lenient because pdftotext's output declares XHTML but behaves like loose
// HTML.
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

// stripInvalidXMLChars drops C0 control bytes other than tab, LF and CR.
// pdftotext sometimes emits raw glyph codes for unusual font encodings, and
// Go's XML parser rejects the whole stream on the first one. Working on bytes
// is safe: these codes never occur inside a multi-byte UTF-8 sequence.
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
// captions, whose blocks are dropped.
var captionPrefix = regexp.MustCompile(`(?i)^(figure|fig\.?|table|tbl\.?|listing|algorithm|algo\.?|alg\.?)\s*\d`)

// renderBboxPage filters the page's blocks (captions, fragments,
// footnotes, rotated text) and emits the kept blocks as paragraphs in
// reading order. It returns (text, openTail): openTail is the final
// paragraph when it ends mid-sentence.
func renderBboxPage(p bbPage) (string, string) {
	if len(p.Blocks) == 0 {
		return "", ""
	}
	medianLineHeight := pageMedianLineHeight(p.Blocks)
	columnWidth, columnCenters := pageColumns(p)

	// Two stages: drop blocks that are always noise, then mark narrow
	// blocks and drop them only when they cluster (a figure region). An
	// isolated narrow block is kept: it may be a column-break continuation
	// like "model." alone at the top of a column.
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
		// Narrow and multi-line: a listing, table or code snippet. Body
		// paragraphs span the column; continuations are single-line.
		if isNarrowBlock(b, columnWidth) && len(b.Lines) >= 2 {
			continue
		}
		narrow := isNarrowBlock(b, columnWidth) || isStubBlock(b)
		// A narrow single-line heading ("REFERENCES", "Acknowledgments")
		// must survive clustering even when other narrow blocks share its
		// y-band; otherwise its section is filed under the previous
		// heading and the chunker's reference-drop pass cannot fire.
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
	// Blocks above the column grid form the page's banner (title, authors,
	// affiliations) and are read top to bottom before any column. Sorting
	// them by column would split a line of authors between columns and
	// move a centred "Abstract" heading away from its abstract.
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

	// A StreamBarrier goes between kept blocks that are not consecutive
	// in the source block order.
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
			// Never fuse across a barrier.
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

// renderBlock joins a block's lines into one or more paragraphs, keeping
// line breaks so splitOnEmbeddedHeadings can find a heading mid-block, and
// dehyphenating at line ends.
//
// One pdftotext block can hold several paragraphs when the layout marks
// breaks only with extra leading (common in two-column papers with run-in
// lead-ins and no indent). It is split where the baseline gap exceeds the
// block's typical spacing by paragraphGapEpsilon.
func renderBlock(b bbBlock) []string {
	var lines []renderedLine
	for _, l := range b.Lines {
		// Superscript footnote markers are kept: the frontend's verbatim
		// matcher fails if a digit pdf.js renders is deleted.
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

// renderBlockLine returns the joined word text of a single bbLine.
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

// paragraphGapEpsilon is the baseline-gap excess, in PDF points, over the
// block's typical gap that marks a paragraph break. Tight layouts add about
// 0.3pt of leading at a break, while body lines wobble by about 0.1pt.
const paragraphGapEpsilon = 0.25

// paragraphBreakLines returns the line indices, in [1, len(lines)), at
// which a new paragraph starts inside a block, from baseline-gap outliers.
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

// pageColumns clusters block xMin values into at most 3 columns (more would
// be figure fragments) and returns the dominant column width and the
// cluster centers.
func pageColumns(p bbPage) (float64, []float64) {
	if len(p.Blocks) == 0 {
		return 0, nil
	}
	widths := make([]float64, 0, len(p.Blocks))
	for _, b := range p.Blocks {
		widths = append(widths, b.XMax-b.XMin)
	}
	sort.Float64s(widths)
	// The 75th percentile width sits in the body band, below full-page
	// figures.
	colWidth := widths[3*len(widths)/4]
	if colWidth <= 0 {
		colWidth = p.Width / 2
	}

	// Only multi-line blocks vote: a centred single-line title-block
	// element would invent a phantom middle column and scramble page 1.
	// Pages without flowing blocks fall back to voting with everything.
	voters := make([]bbBlock, 0, len(p.Blocks))
	for _, b := range p.Blocks {
		if len(b.Lines) >= 2 {
			voters = append(voters, b)
		}
	}
	if len(voters) < 2 {
		voters = p.Blocks
	}

	// Histogram of xMin in 5pt buckets, weighted by block area so tiny
	// figure fragments don't dominate.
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

	// Centers must be at least colWidth/2 apart.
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
// It returns 0, which disables the banner band, for a single-column page,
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

// isRotatedBlock reports whether the block is taller than 3x its width, the
// shape of a rotated running title or arXiv stamp.
func isRotatedBlock(b bbBlock) bool {
	w := b.XMax - b.XMin
	h := b.YMax - b.YMin
	if w <= 0 || h <= 0 {
		return false
	}
	return h > 3*w
}

// isFootnoteBlock reports whether the block sits low on the page in a font
// noticeably smaller than the body's median.
func isFootnoteBlock(b bbBlock, medianLineH, pageH float64) bool {
	if pageH <= 0 || medianLineH <= 0 {
		return false
	}
	if b.YMin < pageH*0.65 {
		return false
	}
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

// isPageNumberBlock reports whether the block holds only a number.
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
var emailWordPattern = regexp.MustCompile(`^[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}$`)

// isAffiliationBlock reports whether the block is an author affiliation
// panel: up to four short lines with at least one email address. Left in, it
// shares a column with body text and fusion glues it onto an unrelated
// paragraph, giving a chunk the frontend cannot highlight. The short-line
// shape spares body paragraphs that mention an email.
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

// isStubBlock reports whether the block is one line of at most two words:
// a figure label ("x", "Mitig.") or a column-break continuation ("model.").
// Stubs are narrow candidates: clustered ones are dropped, isolated ones
// kept.
func isStubBlock(b bbBlock) bool {
	if len(b.Lines) != 1 {
		return false
	}
	if len(b.Lines[0].Words) > 2 {
		return false
	}
	return true
}

// isFragmentedMultiline reports whether a block's lines are mostly short and
// made of short words: a code listing or dense table cells.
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

// isNarrowBlock reports whether a block is much narrower than the column.
func isNarrowBlock(b bbBlock, colWidth float64) bool {
	if colWidth <= 0 {
		return false
	}
	return (b.XMax - b.XMin) < 0.6*colWidth
}

// bbCand is a block's filtering state on one page.
type bbCand struct {
	blk       bbBlock
	orig      int // index into the page's original block order
	col       int
	narrow    bool
	clustered bool
}

// clusterNarrowBlocks marks a narrow candidate as clustered when at least two
// other narrow candidates lie within figureClusterRadius points vertically,
// as in a figure region.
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

// shouldFuse reports whether two adjacent paragraphs should be joined: the
// previous ends mid-sentence and the next starts lowercase, so headings are
// never absorbed.
//
// A short previous fragment without any period is not fused: that is the
// shape of a running author banner ("Jane Doe, John Smith and Ann Lee"),
// which ends in lowercase. A real paragraph ending mid-sentence has an
// earlier sentence terminator.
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
	// A trailing hyphen is always a continuation and overrides the
	// banner check.
	if !strings.HasSuffix(strings.TrimRight(prev, " \t\n"), "-") {
		if !strings.Contains(prev, ".") && utf8.RuneCountInString(prev) < 200 {
			return false
		}
	}
	return true
}

// endsMidSentence reports whether s looks like an unterminated sentence:
// its last non-space rune is a lowercase letter or a trailing hyphen.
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

// joinAcrossBreak concatenates two halves of a paragraph split at a column
// break, dropping a line-end hyphen before a lowercase continuation and
// joining with a space otherwise.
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
