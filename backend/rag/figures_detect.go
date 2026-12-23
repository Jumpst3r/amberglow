package rag

import (
	"math"
	"regexp"
	"sort"
	"strings"
	"unicode"
)

// Figure and table detection.
//
// A PDF has no notion of a figure: it is a caption with some drawing
// operators near it. So detection starts from the captions, which
// pdftotext's word boxes give exactly, and works out which part of the page
// each one describes from what was actually printed there (the page's ink):
// the run of ink touching the caption, up to the nearest body text. Nothing
// here needs a model.
//
// A wrong crop is worse than none, so a caption whose region is unclear
// yields no item (see detectFigures).

const (
	FigureKindFigure = "figure"
	FigureKindTable  = "table"
)

// figureItem is one detected figure or table.
type figureItem struct {
	Key     string // stable within a document: "figure-3", "table-a1"
	Kind    string
	Label   string // as an answer names it: "Figure 3"
	Caption string
	Page    int // 1-based
	Box     bbRect
	Body    string   // a table's cells as aligned text, "" for a figure
	Mention []string // sentences of the paper that name it
}

// bbRect is an area of a page in PDF points, origin top left.
type bbRect struct{ X0, Y0, X1, Y1 float64 }

func (r bbRect) width() float64  { return r.X1 - r.X0 }
func (r bbRect) height() float64 { return r.Y1 - r.Y0 }

func blockRect(b bbBlock) bbRect { return bbRect{b.XMin, b.YMin, b.XMax, b.YMax} }

// textRect is a block's area by its words' usual extent: a superscript or a
// glyph from another font stretches the first and last lines' own boxes.
func textRect(b bbBlock) bbRect {
	r := blockRect(b)
	if len(b.Lines) == 0 {
		return r
	}
	var tops, bottoms []float64
	for _, w := range b.Lines[0].Words {
		tops = append(tops, w.YMin)
	}
	for _, w := range b.Lines[len(b.Lines)-1].Words {
		bottoms = append(bottoms, w.YMax)
	}
	if len(tops) > 0 && len(bottoms) > 0 {
		r.Y0, r.Y1 = medianOf(tops), medianOf(bottoms)
	}
	return r
}

func hOverlap(a, b bbRect) float64 { return math.Min(a.X1, b.X1) - math.Max(a.X0, b.X0) }
func vOverlap(a, b bbRect) float64 { return math.Min(a.Y1, b.Y1) - math.Max(a.Y0, b.Y0) }

// overlapShare is the intersection of two areas as a share of the smaller.
func overlapShare(a, b bbRect) float64 {
	small := math.Min(a.width()*a.height(), b.width()*b.height())
	if small <= 0 {
		return 0
	}
	return math.Max(0, hOverlap(a, b)) * math.Max(0, vOverlap(a, b)) / small
}

// pageInk is a rendered page reduced to where something is printed.
type pageInk struct {
	w, h  int
	scale float64 // pixels per point
	dark  []bool
}

// erase blanks an area (a page number, a running header), so it neither
// joins a figure nor bounds one.
func (p *pageInk) erase(r bbRect) {
	x0, y0, x1, y1 := p.pixels(r)
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			p.dark[y*p.w+x] = false
		}
	}
}

func (p *pageInk) pixels(r bbRect) (x0, y0, x1, y1 int) {
	clamp := func(v float64, hi int) int { return max(0, min(hi, int(v*p.scale))) }
	return clamp(r.X0, p.w), clamp(r.Y0, p.h), clamp(r.X1, p.w), clamp(r.Y1, p.h)
}

// ── Captions ────────────────────────────────────────────────────────────

// figureLabelRe matches the tag and number opening a caption. Case is
// ignored for the tag only; the number may be "3", "3.14", "A1", "S2",
// "G.5" or a Roman numeral ("TABLE IV").
var figureLabelRe = regexp.MustCompile(`^((?i:extended data |supplementary |supplemental )?)((?i:figure|fig|figura|abbildung|abb|scheme|table|tab|tbl|tabelle|tableau|tabla|algorithm|algo|listing))\b\.?\s*((?:[A-Z]\.?)?\d+(?:[.\-–]\d+)*|[IVX]+\b)\s*`)

// captionTag is a parsed caption opening.
type captionTag struct {
	kind   string // FigureKindFigure, FigureKindTable, or "" for one that only bounds others
	label  string
	number string
	style  string // the mark after the number: ":", ".", "|", "–", or ""
	rest   string
}

// parseCaptionTag reads a line as the opening of a caption. What follows the
// number decides, as in opensWithCaption: a mark, a capital, a bracket or
// nothing is a caption; lowercase is a sentence ("Figure 3 shows").
func parseCaptionTag(line string) (captionTag, bool) {
	line = strings.TrimSpace(line)
	m := figureLabelRe.FindStringSubmatchIndex(line)
	if m == nil {
		return captionTag{}, false
	}
	word := strings.ToLower(line[m[4]:m[5]])
	t := captionTag{number: strings.TrimRight(line[m[6]:m[7]], ".-–"), rest: line[m[1]:]}
	if r := firstRune(t.rest); r != 0 {
		switch {
		case strings.ContainsRune(":.|–—", r):
			t.style = string(r)
		case unicode.IsUpper(r), r == '(':
		default:
			return captionTag{}, false
		}
	}
	name := ""
	switch word {
	case "figure", "fig":
		t.kind, name = FigureKindFigure, "Figure"
	case "figura":
		t.kind, name = FigureKindFigure, "Figura"
	case "abbildung", "abb":
		t.kind, name = FigureKindFigure, "Abbildung"
	case "scheme":
		t.kind, name = FigureKindFigure, "Scheme"
	case "table", "tbl", "tab":
		t.kind, name = FigureKindTable, "Table"
	case "tabelle":
		t.kind, name = FigureKindTable, "Tabelle"
	case "tableau":
		t.kind, name = FigureKindTable, "Tableau"
	case "tabla":
		t.kind, name = FigureKindTable, "Tabla"
	default:
		name = "Algorithm"
	}
	if prefix := strings.TrimSpace(line[m[2]:m[3]]); prefix != "" {
		name = strings.ToUpper(prefix[:1]) + strings.ToLower(prefix[1:]) + " " + name
	}
	t.label = name + " " + t.number
	return t, true
}

func (t captionTag) key() string {
	return strings.Trim(nonKeyRe.ReplaceAllString(strings.ToLower(t.label), "-"), "-")
}

var nonKeyRe = regexp.MustCompile(`[^a-z0-9]+`)

func isCaptionLine(l bbLine) bool {
	_, ok := parseCaptionTag(renderBlockLine(l))
	return ok
}

// splitAtCaptions splits a block in which a caption opens after the first
// line, because pdftotext glued it to a figure's labels.
func splitAtCaptions(blocks []bbBlock) []bbBlock {
	out := make([]bbBlock, 0, len(blocks))
	for _, b := range blocks {
		start := 0
		for i := 1; i <= len(b.Lines); i++ {
			if i < len(b.Lines) {
				t, ok := parseCaptionTag(renderBlockLine(b.Lines[i]))
				if !ok || t.style == "" {
					continue
				}
			}
			out = append(out, blockOf(b.Lines[start:i]))
			start = i
		}
	}
	return out
}

// settleCaptions gives each caption block its own lines: pdftotext can glue a
// table's header row to the caption above it, and can cut a caption's first
// line off from the rest.
func settleCaptions(blocks []bbBlock) []bbBlock {
	out := make([]bbBlock, 0, len(blocks))
	for _, b := range blocks {
		if isCaptionLine(b.Lines[0]) {
			for i := 1; i < len(b.Lines); i++ {
				if isGridLine(b.Lines[i]) {
					out = append(out, blockOf(b.Lines[:i]))
					b = blockOf(b.Lines[i:])
					break
				}
			}
		}
		out = append(out, b)
	}
	gone := make([]bool, len(out))
	for i := range out {
		if gone[i] || !isCaptionLine(out[i].Lines[0]) {
			continue
		}
		for again := true; again; {
			again = false
			last := out[i].Lines[len(out[i].Lines)-1]
			h := wordHeight(last)
			for j, b := range out {
				if j == i || gone[j] || isCaptionLine(b.Lines[0]) || isGridLine(b.Lines[0]) {
					continue
				}
				gap := textRect(b).Y0 - textRect(blockOf([]bbLine{last})).Y1
				aligned := math.Abs(b.XMin-out[i].XMin) <= 2 || math.Abs(b.XMin+b.XMax-out[i].XMin-out[i].XMax) <= 4
				if gap < -0.3*h || gap > 0.45*h || !aligned ||
					math.Abs(wordHeight(b.Lines[0])-h) > 0.12*h {
					continue
				}
				out[i] = blockOf(append(append([]bbLine(nil), out[i].Lines...), b.Lines...))
				gone[j], again = true, true
				break
			}
		}
	}
	kept := out[:0]
	for i, b := range out {
		if !gone[i] {
			kept = append(kept, b)
		}
	}
	return kept
}

func blockOf(lines []bbLine) bbBlock {
	b := bbBlock{XMin: math.Inf(1), YMin: math.Inf(1), XMax: math.Inf(-1), YMax: math.Inf(-1), Lines: lines}
	for _, l := range lines {
		b.XMin, b.YMin = math.Min(b.XMin, l.XMin), math.Min(b.YMin, l.YMin)
		b.XMax, b.YMax = math.Max(b.XMax, l.XMax), math.Max(b.YMax, l.YMax)
	}
	return b
}

// ── Page layout ─────────────────────────────────────────────────────────

// bodyText is how the document sets its running text.
type bodyText struct {
	width  float64 // of a full line
	height float64 // of a word
}

// bodyTextOf takes the median over pages of each page's median long line.
func bodyTextOf(pages []bbPage) bodyText {
	var widths, heights []float64
	for _, p := range pages {
		var ws, hs []float64
		for _, b := range p.Blocks {
			for _, l := range b.Lines {
				if len(renderBlockLine(l)) > 30 {
					ws = append(ws, l.XMax-l.XMin)
					hs = append(hs, wordHeight(l))
				}
			}
		}
		if len(ws) > 0 {
			widths = append(widths, medianOf(ws))
			heights = append(heights, medianOf(hs))
		}
	}
	return bodyText{medianOf(widths), medianOf(heights)}
}

func medianOf(xs []float64) float64 {
	if len(xs) == 0 {
		return 0
	}
	s := append([]float64(nil), xs...)
	sort.Float64s(s)
	return s[len(s)/2]
}

// letterShare is the share of a text's non-space characters that are letters.
func letterShare(s string) float64 {
	letters, all := 0, 0
	for _, r := range s {
		if unicode.IsSpace(r) {
			continue
		}
		all++
		if unicode.IsLetter(r) {
			letters++
		}
	}
	if all == 0 {
		return 0
	}
	return float64(letters) / float64(all)
}

// isGridLine reports whether a line is a table row rather than running text:
// its words stand in groups with wide gaps between them.
func isGridLine(l bbLine) bool {
	h := wordHeight(l)
	if h <= 0 {
		return false
	}
	gaps := 0
	for i := 1; i < len(l.Words); i++ {
		if l.Words[i].XMin-l.Words[i-1].XMax > 1.1*h {
			gaps++
		}
	}
	// Words per cell keeps out a stretched line of a paragraph.
	return gaps >= 2 && len(l.Words) <= 5*(gaps+1) || gaps == 1 && len(l.Words) <= 6
}

// wordHeight is a line's usual word height; the line's own is stretched by a
// superscript or a glyph from another font.
func wordHeight(l bbLine) float64 {
	hs := make([]float64, len(l.Words))
	for i, w := range l.Words {
		hs[i] = w.YMax - w.YMin
	}
	return medianOf(hs)
}

// boundsFigures reports whether a block is running text, a heading or a
// caption: something a figure ends at. Labels, legends and table cells are
// not.
func boundsFigures(b bbBlock, body bodyText) bool {
	if isCaptionLine(b.Lines[0]) {
		return true
	}
	if isRotated(b) {
		return false
	}
	full, long, words, grid := 0, false, 0, 0
	for _, l := range b.Lines {
		if isGridLine(l) {
			grid++
			continue
		}
		words += len(l.Words)
		if l.XMax-l.XMin > 0.75*body.width && len(l.Words) >= 6 {
			full++
			long = long || len(l.Words) >= 10 && letterShare(renderBlockLine(l)) > 0.8
		}
	}
	if long {
		return true // a sentence, even one leading into an equation
	}
	if 2*grid > len(b.Lines) {
		return false
	}
	letters := letterShare(blockPlainText(b))
	switch {
	case full >= 2 && letters > 0.72:
		return true
	case len(b.Lines) <= 2 && full >= 1 && letters > 0.8:
		return true
	// A paragraph beside a wrapped figure, narrower than the column.
	case len(b.Lines) >= 4 && letters > 0.8 && float64(words) >= 7*float64(len(b.Lines)):
		return true
	}
	return false
}

// numberedHeadingRe matches a section heading's numbering.
var numberedHeadingRe = regexp.MustCompile(`^(?:\d+(?:\.\d+)*\.?|[A-Z](?:\.\d+)+\.?|[A-Z]\.|[IVX]+\.)\s+\p{Lu}`)

// headingNumberRe matches a section's number standing by itself.
var headingNumberRe = regexp.MustCompile(`^(?:\d+(?:\.\d+)*|[A-Z](?:\.\d+)*|[IVX]+)\.?$`)

// isPageHeading reports whether a block is a section heading: numbered, or
// set larger than the text and starting where the page's text does.
func isPageHeading(p bbPage, b bbBlock, body bodyText) bool {
	text := blockPlainText(b)
	if len(b.Lines) > 2 || len(text) >= 120 || letterShare(text) <= 0.75 {
		return false
	}
	first := b.Lines[0]
	first.Words = first.Words[1:] // a number stands apart from the title
	if isGridLine(first) || isRotated(b) {
		return false
	}
	me := blockRect(b)
	start, number := b.XMin, bbRect{}
	for _, o := range p.Blocks { // its number can be a block of its own
		r := blockRect(o)
		if len(o.Lines) == 1 && r.X1 <= b.XMin && b.XMin-r.X1 < 30 && vOverlap(r, me) > 0.5*me.height() &&
			headingNumberRe.MatchString(blockPlainText(o)) {
			start, number = r.X0, r
			break
		}
	}
	numbered := numberedHeadingRe.MatchString(text)
	if !numbered && wordHeight(b.Lines[0]) < 1.12*body.height {
		return false
	}
	aligned := false
	for _, o := range p.Blocks {
		if len(o.Lines) >= 3 && math.Abs(o.XMin-start) < 2 && o.XMax-o.XMin > 0.75*body.width && !isRotated(o) {
			aligned = true
			break
		}
	}
	if !aligned && !numbered {
		return false
	}
	// A heading has its line to itself; a table's cell does not.
	row := bbRect{start, b.YMin, start + 0.95*body.width, b.YMax}
	if !aligned { // centred
		mid := (b.XMin + b.XMax) / 2
		row.X0, row.X1 = mid-0.47*body.width, mid+0.47*body.width
	}
	for _, o := range p.Blocks {
		r := blockRect(o)
		if r != me && r != number && hOverlap(r, row) > 2 && vOverlap(r, row) > 0.4*row.height() {
			return false
		}
	}
	return true
}

// isRotated reports whether a block is set sideways, like an axis's name.
func isRotated(b bbBlock) bool {
	up, long := 0, 0
	for _, l := range b.Lines {
		for _, w := range l.Words {
			if len(w.Text) < 3 {
				continue
			}
			long++
			if w.YMax-w.YMin > 1.3*(w.XMax-w.XMin) {
				up++
			}
		}
	}
	return 2*up > long
}

// ── Regions ─────────────────────────────────────────────────────────────

const (
	// figureGap is the widest blank band inside one figure, between its
	// panels or a table's row groups.
	figureGap = 28.0
	// captionGap is the widest blank band between a caption and its figure.
	captionGap = 40.0
	// minFigureHeight and minFigureWidth drop rules and stray marks.
	minFigureHeight = 25.0
	minFigureWidth  = 50.0
	// textTail is how far a letter can reach out of its line's box.
	textTail = 7.0
	// figurePadding is the margin left around an item.
	figurePadding = 4.0
	// maxSharedRegion is how much of a region another item may already hold.
	maxSharedRegion = 0.3
)

// figureCandidate is a caption with the regions above and below it.
type figureCandidate struct {
	tag      captionTag
	page     int // 0-based
	block    bbBlock
	up, down figureSide
	box      *bbRect
}

// figureSide is what stands on one side of a caption.
type figureSide struct {
	region *bbRect // nil when there is nothing a caption could name
	cut    bool    // there was something, but only a piece of a larger text
	text   bool    // running text ends the space on this side
	next   bool    // another caption does: the region may well be its own
	noRoom bool    // the page's edge or a heading leaves no space at all
}

// detectFigures finds the figures and tables of a document. pages are the
// parsed layout (left as they are); ink renders one page (0-based) and is
// called only for pages that hold a caption. A page that fails to render
// loses its items, not the document's.
func detectFigures(pages []bbPage, ink func(page int) (*pageInk, error)) []figureItem {
	pages = append([]bbPage(nil), pages...)
	whole := make([]bbPage, len(pages)) // with headers and page numbers
	copy(whole, pages)
	stripRecurringEdgeBlocks(pages)

	body := bodyTextOf(pages)
	if body.width <= 0 {
		return nil
	}
	var all []*figureCandidate
	for i := range pages {
		kept := make([]bbBlock, 0, len(pages[i].Blocks))
		for _, b := range settleCaptions(splitAtCaptions(pages[i].Blocks)) {
			if isEdgeBandBlock(b, pages[i].Height) && isPageNumberBlock(b) {
				continue
			}
			kept = append(kept, b)
		}
		pages[i].Blocks = kept
		for _, b := range kept {
			if t, ok := parseCaptionTag(renderBlockLine(b.Lines[0])); ok && t.kind != "" {
				all = append(all, &figureCandidate{tag: t, page: i, block: b})
			}
		}
	}
	cands := oneCaptionPerLabel(all)

	inks := map[int]*pageInk{}
	for _, c := range cands {
		p, seen := inks[c.page]
		if !seen {
			var err error
			if p, err = ink(c.page); err != nil {
				p = nil
			}
			if p != nil {
				eraseFurniture(p, whole[c.page], pages[c.page])
			}
			inks[c.page] = p
		}
		if p != nil {
			c.locate(pages[c.page], p, body)
		}
	}
	assignRegions(cands)

	var out []figureItem
	for _, c := range cands {
		if c.box == nil {
			continue
		}
		caption := collapseSpaces(joinBlockLines(blockLineTexts(c.block)))
		it := figureItem{
			Key: c.tag.key(), Kind: c.tag.kind, Label: c.tag.label, Caption: caption,
			Page: c.page + 1, Box: *c.box,
		}
		if c.tag.kind == FigureKindTable {
			it.Body = layoutText(whole[c.page], *c.box)
		}
		out = append(out, it)
	}
	return out
}

func blockLineTexts(b bbBlock) []string {
	out := make([]string, len(b.Lines))
	for i, l := range b.Lines {
		out[i] = renderBlockLine(l)
	}
	return out
}

// eraseFurniture blanks the headers, footers and page numbers that were
// dropped from the page's blocks.
func eraseFurniture(p *pageInk, whole, kept bbPage) {
	for _, b := range whole.Blocks {
		if !isEdgeBandBlock(b, whole.Height) {
			continue
		}
		r, still := blockRect(b), false
		for _, k := range kept.Blocks {
			if overlapShare(r, blockRect(k)) > 0.5 {
				still = true
				break
			}
		}
		if !still {
			p.erase(bbRect{r.X0 - 1, r.Y0 - 1, r.X1 + 1, r.Y1 + 1})
		}
	}
}

// oneCaptionPerLabel keeps one caption for each label, in reading order: a
// reference that opens a line ("Figure 3. We then") can look like a second
// one. The document's own caption style ("Figure 3:" or "Figure 3 |")
// decides, then the longer mark.
func oneCaptionPerLabel(all []*figureCandidate) []*figureCandidate {
	styles := map[string]int{}
	for _, c := range all {
		styles[c.tag.kind+c.tag.style]++
	}
	rank := func(c *figureCandidate) int {
		n := 2 * styles[c.tag.kind+c.tag.style]
		if c.tag.style != "" {
			n++
		}
		return n
	}
	best := map[string]*figureCandidate{}
	for _, c := range all {
		if b := best[c.tag.key()]; b == nil || rank(c) > rank(b) {
			best[c.tag.key()] = c
		}
	}
	var out []*figureCandidate
	for _, c := range all {
		if best[c.tag.key()] == c {
			out = append(out, c)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].page != out[j].page {
			return out[i].page < out[j].page
		}
		return out[i].block.YMin < out[j].block.YMin
	})
	return out
}

// locate works out the regions above and below a caption.
func (c *figureCandidate) locate(page bbPage, ink *pageInk, body bodyText) {
	W := page.Width
	cap := textRect(c.block)
	x0, x1 := 0.06*W, 0.94*W
	if body.width < 0.45*W && cap.width() < 1.15*body.width {
		if (cap.X0+cap.X1)/2 < W/2 {
			x0, x1 = 0.05*W, W/2-2
		} else {
			x0, x1 = W/2+2, 0.95*W
		}
	}
	// Text beside this caption, or another caption beside or near it, shares
	// the page's width with it: the region stays on this caption's side.
	var left, right []bbRect
	for _, b := range page.Blocks {
		r := textRect(b)
		if r == cap || r.X1 < x0 || r.X0 > x1 {
			continue
		}
		near := vOverlap(r, cap)
		if near < 6 && !(isCaptionLine(b.Lines[0]) && near > -nearCaption) {
			continue
		}
		if !boundsFigures(b, body) && len(b.Lines) <= 2 {
			continue
		}
		if r.X0 >= cap.X1-2 {
			right = append(right, r)
		} else if r.X1 <= cap.X0+2 {
			left = append(left, r)
		}
	}
	c.up = c.side(page, ink, body, x0, x1, left, right, true)
	c.down = c.side(page, ink, body, x0, x1, left, right, false)
}

// nearCaption is how far above or below a caption another one may stand and
// still belong to an item beside it.
const nearCaption = 80.0

// side is the region above or below the caption, between x0 and x1 less what
// the blocks to its left and right take.
func (c *figureCandidate) side(page bbPage, ink *pageInk, body bodyText, x0, x1 float64, left, right []bbRect, up bool) figureSide {
	cap := textRect(c.block)
	lo, hi := x0, x1
	for _, r := range right {
		hi = math.Min(hi, (cap.X1+r.X0)/2)
	}
	for _, r := range left {
		lo = math.Max(lo, (cap.X0+r.X1)/2)
	}
	area, _, _ := c.span(page, body, lo, hi, up)
	if len(left)+len(right) > 0 {
		// The content need not stop halfway: find the blank band between
		// the two.
		lo, hi = x0, x1
		top, bottom := area.Y0, math.Min(area.Y1, area.Y0+gutterDepth)
		if up {
			top, bottom = math.Max(area.Y0, area.Y1-gutterDepth), area.Y1
		}
		for _, r := range right {
			hi = math.Min(hi, ink.gutter(cap.X1, r.X0, top, bottom))
		}
		for _, r := range left {
			lo = math.Max(lo, ink.gutter(r.X1, cap.X0, top, bottom))
		}
	}
	area, text, next := c.span(page, body, lo, hi, up)
	out := figureSide{text: text, next: next}
	out.region = inkRegion(ink, area, up)
	near := ink.rules(bbRect{lo, area.Y0, hi, area.Y1}, minRule*body.width)
	closed := false
	if text && len(near) > 0 {
		// Text set in a frame of rules: go on to the rule that closes it.
		if r := c.framed(page, ink, body, lo, hi, up); r != nil {
			closed = true
			beyond := up && r.Y0 < area.Y0 || !up && r.Y1 > area.Y1
			stray := false // text left outside the frame, more than a header row
			if in := out.region; in != nil {
				stray = up && r.Y0-in.Y0 > maxHeaderAbove || !up && in.Y1-r.Y1 > maxHeaderAbove
			}
			if beyond || stray {
				if up {
					r.Y1 = math.Min(r.Y1, area.Y1)
				} else {
					r.Y0 = math.Max(r.Y0, area.Y0)
				}
				if in := out.region; in != nil { // labels outside the frame
					u := bbRect{math.Min(r.X0, in.X0), math.Min(r.Y0, in.Y0), math.Max(r.X1, in.X1), math.Max(r.Y1, in.Y1)}
					if stray && up {
						u.Y0 = r.Y0
					} else if stray {
						u.Y1 = r.Y1
					}
					*r = u
				}
				out.region, out.text = r, false
				return out
			}
		}
	}
	if out.region == nil {
		out.noRoom = !text && !next && area.height() < minFigureHeight
		return out
	}
	if !text {
		return out
	}
	// Ink right up against running text is the rest of that text: a box of
	// sample text taken for a paragraph halfway through. So is something
	// that a rule closes on the caption's side only.
	r := out.region
	gap := r.Y0 + figurePadding - area.Y0
	if !up {
		gap = area.Y1 - r.Y1 + figurePadding
	}
	half := false
	if len(near) > 0 && !closed {
		first, last := near[0], near[len(near)-1]
		if up {
			half = last.Y1 > r.Y1-2*figurePadding && first.Y0 > r.Y0+2*figurePadding
		} else {
			half = first.Y0 < r.Y0+2*figurePadding && last.Y1 < r.Y1-2*figurePadding
		}
	}
	if gap < textLeading || half {
		out.region, out.cut = nil, true
	}
	return out
}

// maxHeaderAbove is the most a table's header can reach past its first rule.
const maxHeaderAbove = 45.0

// minRule is the shortest horizontal line that counts as a rule closing an
// item, as a share of a full line of text.
const minRule = 0.3

// framed is the region between the rule next to a caption and the furthest
// rule of the same length beyond it, when only text set between the two rules
// stands in between. Papers print examples, prompts and wordy tables so.
func (c *figureCandidate) framed(page bbPage, ink *pageInk, body bodyText, x0, x1 float64, up bool) *bbRect {
	cap := textRect(c.block)
	area := bbRect{x0, cap.Y1 + 1, x1, 0.95 * page.Height}
	if up {
		area.Y0, area.Y1 = 0.05*page.Height, cap.Y0-1
	}
	var prose []bbRect
	for _, b := range page.Blocks {
		r := textRect(b)
		if r == cap || hOverlap(r, area) <= 0 {
			continue
		}
		if !isCaptionLine(b.Lines[0]) {
			if boundsFigures(b, body) || isPageHeading(page, b, body) {
				prose = append(prose, r)
			}
			continue
		}
		if up && r.Y1 <= cap.Y0 {
			area.Y0 = math.Max(area.Y0, r.Y1)
		} else if !up && r.Y0 >= cap.Y1 {
			area.Y1 = math.Min(area.Y1, r.Y0)
		}
	}
	rules := ink.rules(area, minRule*body.width)
	if up {
		for i, j := 0, len(rules)-1; i < j; i, j = i+1, j-1 {
			rules[i], rules[j] = rules[j], rules[i]
		}
	}
	if len(rules) < 2 {
		return nil
	}
	first, far := rules[0], rules[0]
	if up && cap.Y0-first.Y1 > captionGap || !up && first.Y0-cap.Y1 > captionGap {
		return nil
	}
	for _, r := range rules[1:] {
		if math.Abs(r.X0-first.X0) > 2 || math.Abs(r.X1-first.X1) > 2 {
			continue
		}
		between := bbRect{first.X0, math.Min(r.Y0, far.Y0), first.X1, math.Max(r.Y1, far.Y1)}
		inside := true
		for _, t := range prose {
			if vOverlap(t, between) > 1 && (t.X0 < between.X0+2 || t.X1 > between.X1-1) {
				inside = false
				break
			}
		}
		if !inside {
			break
		}
		far = r
	}
	if far == first {
		return nil
	}
	box := bbRect{first.X0 - figurePadding, math.Min(first.Y0, far.Y0) - figurePadding, first.X1 + figurePadding, math.Max(first.Y1, far.Y1) + figurePadding}
	if box.height() < minFigureHeight || box.width() < minFigureWidth {
		return nil
	}
	return &box
}

// gutterDepth is how far from the caption the blank band between two items
// side by side is looked for: further off, text may run across both.
const gutterDepth = 60.0

// textLeading is less than the space left between a figure and the text
// around it, and more than that between two lines of text.
const textLeading = 1.0

// span is the area between a caption and the nearest text above or below it,
// and whether that text is running text or another caption (neither: a
// heading or the page's edge).
func (c *figureCandidate) span(page bbPage, body bodyText, x0, x1 float64, up bool) (area bbRect, text, caption bool) {
	cap := textRect(c.block)
	top, bottom := 0.05*page.Height, 0.95*page.Height
	abstract := 0.0
	if c.page == 0 {
		abstract = abstractTop(page)
	}
	for _, b := range page.Blocks {
		r := textRect(b)
		if r == cap || math.Min(r.X1, x1)-math.Max(r.X0, x0) <= 10 {
			continue
		}
		title := r.Y1 < abstract && cap.Y0 > abstract
		if !title && !boundsFigures(b, body) && !isPageHeading(page, b, body) {
			continue
		}
		if up && r.Y1 <= cap.Y0+4 && r.Y1 > top {
			top = r.Y1
		} else if !up && r.Y0 >= cap.Y1-4 && r.Y0 < bottom {
			bottom = r.Y0
		} else {
			continue
		}
		caption = isCaptionLine(b.Lines[0])
		text = !title && !caption && !isPageHeading(page, b, body)
	}
	if up {
		return bbRect{x0, top + 1, x1, cap.Y0 - 1}, text, caption
	}
	return bbRect{x0, cap.Y1 + 1, x1, bottom - 1}, text, caption
}

// abstractTop is where the first page's abstract starts (0 when it has no
// such heading): everything above it is the title block.
func abstractTop(p bbPage) float64 {
	for _, b := range p.Blocks {
		if strings.HasPrefix(strings.ToLower(renderBlockLine(b.Lines[0])), "abstract") {
			return b.YMin
		}
	}
	return 0
}

// gutter is the middle of the widest blank vertical band between x0 and x1
// over the rows y0 to y1, or of x0 and x1 when there is none. A table's
// horizontal rules do not count: they can reach further than its cells.
func (p *pageInk) gutter(x0, x1, y0, y1 float64) float64 {
	a, top, b, bot := p.pixels(bbRect{x0, y0, x1, y1})
	bestStart, best, start := 0, 0, a
	for x := a; x <= b; x++ {
		if x < b && !p.printedColumn(x, top, bot) {
			continue
		}
		if x-start > best {
			bestStart, best = start, x-start
		}
		start = x + 1
	}
	if best < 2 {
		return (x0 + x1) / 2
	}
	return (float64(bestStart) + float64(best)/2) / p.scale
}

// rules are the horizontal lines at least long points long inside an area,
// from the top down.
func (p *pageInk) rules(r bbRect, long float64) []bbRect {
	x0, y0, x1, y1 := p.pixels(r)
	var out []bbRect
	for y := y0; y < y1; y++ {
		best, from, start := 0, 0, x0
		for x := x0; x <= x1; x++ {
			if x < x1 && p.dark[y*p.w+x] {
				continue
			}
			if x-start > best {
				best, from = x-start, start
			}
			start = x + 1
		}
		if float64(best) < long*p.scale {
			continue
		}
		line := bbRect{float64(from) / p.scale, float64(y) / p.scale, float64(from+best) / p.scale, float64(y+1) / p.scale}
		if n := len(out); n > 0 && line.Y0-out[n-1].Y1 < 0.5/p.scale { // a thick one
			out[n-1].Y1 = line.Y1
			continue
		}
		out = append(out, line)
	}
	// A picture's dark area is not a rule.
	kept := out[:0]
	for _, l := range out {
		if l.height() <= 3 {
			kept = append(kept, l)
		}
	}
	return kept
}

// printedColumn reports whether a pixel column holds anything but horizontal
// rules between two rows.
func (p *pageInk) printedColumn(x, top, bot int) bool {
	const ruleThick, ruleLong = 3, 30
	for y := top; y < bot; {
		if !p.dark[y*p.w+x] {
			y++
			continue
		}
		start := y
		for y < bot && p.dark[y*p.w+x] {
			y++
		}
		if y-start > ruleThick {
			return true
		}
		row := start * p.w
		l, r := x, x
		for l > 0 && p.dark[row+l-1] {
			l--
		}
		for r < p.w-1 && p.dark[row+r+1] {
			r++
		}
		if r-l < ruleLong {
			return true
		}
	}
	return false
}

// inkRegion is the run of ink in area nearest the caption (at its bottom edge
// when up, else at its top), trimmed to what is printed, or nil when there is
// none close enough or it is too small to be a figure.
func inkRegion(p *pageInk, area bbRect, up bool) *bbRect {
	x0, y0, x1, y1 := p.pixels(area)
	if x1-x0 < 2 || y1-y0 < 2 {
		return nil
	}
	count := func(y int) int {
		n := 0
		for x := x0; x < x1; x++ {
			if p.dark[y*p.w+x] {
				n++
			}
		}
		return n
	}
	// Letters reach past the box pdftotext gives them, so the area can open
	// or close on the last pixels of the text that bounds it.
	tail := int(textTail * p.scale)
	for y := y0; y < y1 && y-y0 <= tail; y++ {
		if count(y) == 0 {
			y0 = y
			break
		}
	}
	for y := y1 - 1; y >= y0 && y1-1-y <= tail; y-- {
		if count(y) == 0 {
			y1 = y + 1
			break
		}
	}
	var rows []int
	total := 0
	for y := y0; y < y1; y++ {
		n := count(y)
		if n > 0 {
			rows = append(rows, y)
			total += n
		}
	}
	if total < 60 {
		return nil
	}
	gap, first := int(figureGap*p.scale), int(captionGap*p.scale)
	var top, bot int
	if up {
		if y1-rows[len(rows)-1] > first {
			return nil
		}
		k := len(rows) - 1
		for k > 0 && rows[k]-rows[k-1] <= gap {
			k--
		}
		top, bot = rows[k], rows[len(rows)-1]
	} else {
		if rows[0]-y0 > first {
			return nil
		}
		k := 0
		for k < len(rows)-1 && rows[k+1]-rows[k] <= gap {
			k++
		}
		top, bot = rows[0], rows[k]
	}
	left, right := x1, x0
	for y := top; y <= bot; y++ {
		for x := x0; x < x1; x++ {
			if p.dark[y*p.w+x] {
				left, right = min(left, x), max(right, x)
			}
		}
	}
	r := &bbRect{float64(left) / p.scale, float64(top) / p.scale, float64(right+1) / p.scale, float64(bot+1) / p.scale}
	if r.height() < minFigureHeight || r.width() < minFigureWidth {
		return nil
	}
	// A margin, but not into the text around.
	edge := bbRect{float64(x0) / p.scale, float64(y0) / p.scale, float64(x1) / p.scale, float64(y1) / p.scale}
	r.X0, r.Y0 = math.Max(edge.X0, r.X0-figurePadding), math.Max(edge.Y0, r.Y0-figurePadding)
	r.X1, r.Y1 = math.Min(edge.X1, r.X1+figurePadding), math.Min(edge.Y1, r.Y1+figurePadding)
	return r
}

// assignRegions gives each caption the region on the side this document puts
// its captions on, told by the captions with a region on one side only. The
// other side is second choice, and only where it is not likely to be another
// caption's. No two items share a region: a caption left with neither gets
// none.
func assignRegions(cands []*figureCandidate) {
	above := map[string]bool{}   // kind → its content stands above the caption
	settled := map[string]bool{} // kind → this document leaves no doubt
	for _, kind := range []string{FigureKindFigure, FigureKindTable} {
		up, down := 0, 0
		for _, c := range cands {
			if c.tag.kind != kind || (c.up.region == nil) == (c.down.region == nil) {
				continue
			}
			if c.up.region != nil {
				up++
			} else {
				down++
			}
		}
		above[kind] = up > down || up == down && kind == FigureKindFigure
		settled[kind] = up+down >= 4 && max(up, down) >= 4*min(up, down)
	}
	sides := func(c *figureCandidate) (usual, other figureSide) {
		if above[c.tag.kind] {
			return c.up, c.down
		}
		return c.down, c.up
	}
	order := append([]*figureCandidate(nil), cands...)
	rank := func(c *figureCandidate) int {
		if usual, _ := sides(c); usual.noRoom {
			return 0 // its content can only be on the other side
		}
		n := 1
		if c.tag.kind != FigureKindFigure {
			n += 2
		}
		if (c.up.region == nil) == (c.down.region == nil) {
			n++
		}
		return n
	}
	sort.SliceStable(order, func(i, j int) bool { return rank(order[i]) < rank(order[j]) })
	var done []*figureCandidate
	free := func(c *figureCandidate, r *bbRect) bool {
		for _, d := range done {
			if d.page == c.page && overlapShare(*r, *d.box) >= maxSharedRegion {
				return false
			}
		}
		return true
	}
	for _, c := range order {
		usual, other := sides(c)
		switch {
		case usual.region != nil && free(c, usual.region):
			c.box = usual.region
		case other.region == nil || !free(c, other.region):
			continue
		case usual.noRoom:
			c.box = other.region
		case usual.cut || other.next || usual.region == nil && usual.text && settled[c.tag.kind]:
			continue
		default:
			c.box = other.region
		}
		done = append(done, c)
	}
}

// ── A table's text ──────────────────────────────────────────────────────

// layoutText is the text printed inside an area, one line per printed row
// with its columns kept apart by spaces, as `pdftotext -layout` prints it.
func layoutText(p bbPage, area bbRect) string {
	type cell struct {
		x0, x1, mid, h float64
		text           string
	}
	var cells []cell
	for _, b := range p.Blocks {
		for _, l := range b.Lines {
			for _, w := range l.Words {
				mx, my := (w.XMin+w.XMax)/2, (w.YMin+w.YMax)/2
				if mx < area.X0-1 || mx > area.X1+1 || my < area.Y0-1 || my > area.Y1+1 {
					continue
				}
				cells = append(cells, cell{w.XMin, w.XMax, my, w.YMax - w.YMin, w.Text})
			}
		}
	}
	if len(cells) == 0 {
		return ""
	}
	sort.SliceStable(cells, func(i, j int) bool { return cells[i].mid < cells[j].mid })
	chars, wide := 0, 0.0
	var heights []float64
	for _, c := range cells {
		chars += len([]rune(c.text))
		wide += c.x1 - c.x0
		heights = append(heights, c.h)
	}
	charW, rowH := wide/float64(max(1, chars)), medianOf(heights)
	if charW <= 0 {
		return ""
	}
	var lines []string
	for i := 0; i < len(cells); {
		j := i + 1
		for j < len(cells) && cells[j].mid-cells[i].mid < 0.5*rowH {
			j++
		}
		row := append([]cell(nil), cells[i:j]...)
		i = j
		sort.SliceStable(row, func(a, b int) bool { return row[a].x0 < row[b].x0 })
		var b strings.Builder
		col := 0
		for k, c := range row {
			if k > 0 {
				pad := 1
				if c.x0-row[k-1].x1 > 0.8*rowH {
					pad = max(3, min(24, int((c.x0-area.X0)/charW)-col))
				}
				b.WriteString(strings.Repeat(" ", pad))
				col += pad
			}
			b.WriteString(c.text)
			col += len([]rune(c.text))
		}
		lines = append(lines, b.String())
	}
	return strings.Join(lines, "\n")
}

// ── Mentions ────────────────────────────────────────────────────────────

// maxFigureMentions and maxMentionRunes bound what is kept of a paper's own
// sentences about an item.
const (
	maxFigureMentions = 3
	maxMentionRunes   = 400
)

// figureRefRe matches a reference to a figure or table anywhere in a text.
var figureRefRe = regexp.MustCompile(`((?i:extended data |supplementary |supplemental )?)\b((?i:figures?|figs?|figura|abbildung|abb|scheme|tables?|tab|tbl|tabelle|tableau|tabla))\b\.?\s*((?:[A-Z]\.?)?\d+(?:[.\-–]\d+)*|[IVX]+\b)`)

// FigureRefKeys returns the keys of the figures and tables a text names, in
// order of first mention: "see Fig. 3a and Table 2" gives "figure-3" and
// "table-2".
func FigureRefKeys(text string) []string {
	var out []string
	seen := map[string]bool{}
	for _, m := range figureRefRe.FindAllStringSubmatch(text, -1) {
		word := strings.TrimSuffix(strings.ToLower(m[2]), "s")
		if t, ok := parseCaptionTag(m[1] + word + " " + m[3]); ok && t.kind != "" && !seen[t.key()] {
			seen[t.key()] = true
			out = append(out, t.key())
		}
	}
	return out
}

// attachMentions fills in, for each item, the sentences of the paper's body
// text (one string per page) that name it.
func attachMentions(items []figureItem, pages []string) {
	byKey := map[string]*figureItem{}
	for i := range items {
		byKey[items[i].Key] = &items[i]
	}
	for _, page := range pages {
		for _, para := range strings.Split(page, "\n\n") {
			para = collapseSpaces(strings.ReplaceAll(para, StreamBarrier, " "))
			for _, s := range mentionSentences(para) {
				for _, key := range FigureRefKeys(s) {
					it := byKey[key]
					if it == nil || len(it.Mention) >= maxFigureMentions {
						continue
					}
					if r := []rune(s); len(r) > maxMentionRunes {
						s = string(r[:maxMentionRunes]) + "…"
					}
					it.Mention = append(it.Mention, s)
				}
			}
		}
	}
}

// mentionSentences splits a paragraph into sentences without breaking at
// "Fig. 3" or "Tab. 2".
func mentionSentences(para string) []string {
	var out []string
	start := 0
	rs := []rune(para)
	for i := 0; i < len(rs)-2; i++ {
		if !strings.ContainsRune(".!?", rs[i]) || rs[i+1] != ' ' || !(unicode.IsUpper(rs[i+2]) || rs[i+2] == '(') {
			continue
		}
		s := string(rs[start : i+1])
		if abbrevEndRe.MatchString(s) {
			continue
		}
		out = append(out, strings.TrimSpace(s))
		start = i + 2
	}
	if s := strings.TrimSpace(string(rs[start:])); s != "" {
		out = append(out, s)
	}
	return out
}

var abbrevEndRe = regexp.MustCompile(`(?i)\b(?:fig|figs|tab|tbl|abb|eq|eqs|sec|al|etc|vs|cf|e\.g|i\.e|resp|no|[a-z])\.$`)
