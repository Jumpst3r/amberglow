package websnapshot

import (
	_ "embed"
	"errors"
	"fmt"
	"math"
	"strings"
	"unicode/utf8"

	"github.com/signintech/gopdf"
)

var (
	//go:embed fonts/NotoSans-Regular.ttf
	fontRegular []byte
	//go:embed fonts/NotoSans-Bold.ttf
	fontBold []byte
	//go:embed fonts/NotoSans-Italic.ttf
	fontItalic []byte
	//go:embed fonts/NotoSansMono-Regular.ttf
	fontMono []byte
)

// Header is what the import knows about the page, printed above its text so
// a passage quoted from the PDF can be traced to where it came from.
type Header struct {
	Title string `json:"title"`
	URL   string `json:"url"`
	// Saved is when Zotero took the snapshot, as the export gives it.
	Saved string `json:"saved"`
	// By says what saved the page, as it reads after "saved" ("with the
	// browser extension"); empty for a Zotero snapshot.
	By string `json:"by,omitempty"`
}

// A4 in points, with the margins of a printed article.
const (
	pageW    = 595.28
	pageH    = 841.89
	margin   = 60.0
	contentW = pageW - 2*margin
	bottom   = pageH - margin
	indentPt = 16.0
)

var errPageLimit = errors.New("page limit reached")

type renderer struct {
	pdf   *gopdf.GoPdf
	lim   Limits
	y     float64
	pages int
	font  string
	size  float64
}

// render typesets doc as a PDF and returns its bytes.
func render(doc *document, hdr Header, lim Limits) ([]byte, error) {
	pdf := &gopdf.GoPdf{}
	pdf.Start(gopdf.Config{PageSize: *gopdf.PageSizeA4, Unit: gopdf.UnitPT})
	pdf.SetCompressLevel(6)
	opt := gopdf.TtfOption{
		// A character the font lacks prints as "?" rather than vanishing, so
		// the text still shows something was there.
		OnGlyphNotFoundSubstitute: func(rune) rune { return '?' },
	}
	for name, data := range map[string][]byte{"sans": fontRegular, "sans-bold": fontBold, "sans-italic": fontItalic, "mono": fontMono} {
		if err := pdf.AddTTFFontDataWithOption(name, data, opt); err != nil {
			return nil, fmt.Errorf("load font %s: %w", name, err)
		}
	}
	title := firstNonEmpty(hdr.Title, doc.title, "Saved web page")
	pdf.SetInfo(gopdf.PdfInfo{Title: title, Subject: hdr.URL, Creator: "Amberglow web snapshot", Producer: "Amberglow"})

	r := &renderer{pdf: pdf, lim: lim}
	if err := r.newPage(); err != nil {
		return nil, err
	}
	err := r.header(title, hdr)
	for i := 0; err == nil && i < len(doc.blocks); i++ {
		err = r.block(doc.blocks[i])
	}
	switch {
	case errors.Is(err, errPageLimit):
		doc.truncated = true
	case err != nil:
		return nil, err
	}
	if doc.truncated {
		if err := r.note("The page was longer than a converted snapshot keeps; the rest was left out."); err != nil && !errors.Is(err, errPageLimit) {
			return nil, err
		}
	}
	return pdf.GetBytesPdfReturnErr()
}

func (r *renderer) newPage() error {
	if r.pages >= r.lim.MaxPages {
		return errPageLimit
	}
	r.pdf.AddPage()
	r.pages++
	r.y = margin
	r.font, r.size = "", 0
	return nil
}

// space ensures h points are left on the page, starting a new one if not.
func (r *renderer) space(h float64) error {
	if r.y+h > bottom && r.y > margin {
		return r.newPage()
	}
	return nil
}

func (r *renderer) setFont(name string, size float64) error {
	if name == r.font && size == r.size {
		return nil
	}
	if err := r.pdf.SetFont(name, "", size); err != nil {
		return err
	}
	r.font, r.size = name, size
	return nil
}

func fontFor(st style) string {
	switch {
	case st&styleMono != 0:
		return "mono"
	case st&styleBold != 0:
		return "sans-bold"
	case st&styleItalic != 0:
		return "sans-italic"
	}
	return "sans"
}

// header prints the page's title, where it lives and how it got here.
func (r *renderer) header(title string, hdr Header) error {
	if err := r.paragraph([]run{{text: title, st: styleBold}}, 18, 0, false, ""); err != nil {
		return err
	}
	r.pdf.SetTextColor(90, 90, 90)
	defer r.pdf.SetTextColor(0, 0, 0)
	if hdr.URL != "" {
		if err := r.paragraph([]run{{text: hdr.URL}}, 8.5, 0, false, ""); err != nil {
			return err
		}
	}
	prov := "Web page snapshot"
	by := hdr.By
	if by == "" {
		by = "by Zotero"
	}
	if hdr.Saved != "" {
		prov += " saved " + by + " on " + hdr.Saved
	} else if hdr.By != "" {
		prov += " saved " + by
	}
	prov += ". Converted to PDF by Amberglow: the text and images of the page, without its scripts, forms or anything loaded from the web."
	if err := r.paragraph([]run{{text: prov, st: styleItalic}}, 8.5, 0, false, ""); err != nil {
		return err
	}
	return r.rule()
}

func (r *renderer) note(text string) error {
	r.pdf.SetTextColor(90, 90, 90)
	defer r.pdf.SetTextColor(0, 0, 0)
	return r.paragraph([]run{{text: text, st: styleItalic}}, 8.5, 0, false, "")
}

func (r *renderer) rule() error {
	if err := r.space(14); err != nil {
		return err
	}
	r.y += 4
	r.pdf.SetStrokeColor(190, 190, 190)
	r.pdf.SetLineWidth(0.6)
	r.pdf.Line(margin, r.y, margin+contentW, r.y)
	r.y += 10
	return nil
}

var headingSizes = [7]float64{0, 17, 14.5, 12.5, 11.5, 11, 11}

func (r *renderer) block(b block) error {
	indent := float64(min(b.indent, 6)) * indentPt
	switch b.kind {
	case blockHeading:
		r.y += 6
		runs := make([]run, len(b.runs))
		for i, x := range b.runs {
			runs[i] = run{text: x.text, st: x.st | styleBold}
		}
		return r.paragraph(runs, headingSizes[min(max(b.level, 1), 6)], indent, b.quote, "")
	case blockListItem:
		return r.paragraph(b.runs, 10.5, indent, b.quote, b.marker)
	case blockCode:
		return r.code(b.runs, indent)
	case blockCaption:
		r.pdf.SetTextColor(70, 70, 70)
		defer r.pdf.SetTextColor(0, 0, 0)
		runs := make([]run, len(b.runs))
		for i, x := range b.runs {
			runs[i] = run{text: x.text, st: x.st | styleItalic}
		}
		return r.paragraph(runs, 9, indent, b.quote, "")
	case blockImage:
		return r.image(b.image, indent)
	case blockRule:
		return r.rule()
	}
	return r.paragraph(b.runs, 10.5, indent, b.quote, "")
}

// piece is a word, or part of one, in one font.
type piece struct {
	text  string
	font  string
	width float64
	space bool // a space precedes it on the line
}

// paragraph wraps runs to the column and prints them, with a list marker
// hanging in the indent and a bar beside quoted text.
func (r *renderer) paragraph(runs []run, size, indent float64, quote bool, marker string) error {
	if marker != "" && indent < indentPt {
		indent = indentPt
	}
	x0 := margin + indent
	width := contentW - indent
	lineH := size * 1.45

	var line []piece
	lineW := 0.0
	first := true
	flushLine := func() error {
		if err := r.space(lineH); err != nil {
			return err
		}
		if first && marker != "" {
			if err := r.setFont("sans", size); err != nil {
				return err
			}
			mw, _ := r.pdf.MeasureTextWidth(marker)
			r.pdf.SetXY(x0-mw-5, r.y)
			if err := r.pdf.Cell(nil, marker); err != nil {
				return err
			}
		}
		x := x0
		for _, p := range line {
			if err := r.setFont(p.font, size); err != nil {
				return err
			}
			if p.space {
				sw, _ := r.pdf.MeasureTextWidth(" ")
				x += sw
			}
			r.pdf.SetXY(x, r.y)
			if err := r.pdf.Cell(nil, p.text); err != nil {
				return err
			}
			x += p.width
		}
		if quote {
			r.pdf.SetStrokeColor(200, 200, 200)
			r.pdf.SetLineWidth(1.5)
			r.pdf.Line(x0-8, r.y, x0-8, r.y+lineH)
		}
		r.y += lineH
		line, lineW, first = line[:0], 0, false
		return nil
	}

	pendingSpace := false
	for _, rn := range runs {
		font := fontFor(rn.st)
		if err := r.setFont(font, size); err != nil {
			return err
		}
		spaceW, _ := r.pdf.MeasureTextWidth(" ")
		for i, para := range strings.Split(rn.text, "\n") {
			if i > 0 {
				if err := flushLine(); err != nil {
					return err
				}
				pendingSpace = false
			}
			if strings.HasPrefix(para, " ") {
				pendingSpace = true
			}
			words := strings.Fields(para)
			for j, w := range words {
				space := (j > 0 || pendingSpace) && len(line) > 0
				if err := r.setFont(font, size); err != nil {
					return err
				}
				ww, err := r.pdf.MeasureTextWidth(w)
				if err != nil {
					return err
				}
				extra := 0.0
				if space {
					extra = spaceW
				}
				if lineW+extra+ww > width && len(line) > 0 {
					if err := flushLine(); err != nil {
						return err
					}
					space, extra = false, 0
				}
				// A word wider than the column (a URL, a hash) is broken across
				// lines, at least one character per line.
				for ww > width {
					head, rest := r.fit(w, width-lineW-extra, len(line) == 0)
					if head != "" {
						hw, _ := r.pdf.MeasureTextWidth(head)
						line = append(line, piece{text: head, font: font, width: hw, space: space})
						w = rest
					}
					if err := flushLine(); err != nil {
						return err
					}
					space, extra = false, 0
					if err := r.setFont(font, size); err != nil {
						return err
					}
					ww = r.measureCapped(w)
				}
				line = append(line, piece{text: w, font: font, width: ww, space: space})
				lineW += extra + ww
			}
			pendingSpace = strings.HasSuffix(para, " ") && para != ""
		}
	}
	if len(line) > 0 {
		if err := flushLine(); err != nil {
			return err
		}
	}
	r.y += size * 0.55
	return nil
}

// fit returns the longest prefix of w (in whole runes) that fits avail
// points in the current font, and the rest. With force, at least one rune is
// returned even when none fits, so a caller breaking a word always advances.
// It measures only prefixes up to what fits (or maxLineBytes), never the
// whole of a long word, which would make breaking one quadratic in its
// length.
func (r *renderer) fit(w string, avail float64, force bool) (string, string) {
	end := 0
	cut := func() (string, string) {
		if end == 0 && force && w != "" {
			_, n := utf8.DecodeRuneInString(w)
			end = n
		}
		return w[:end], w[end:]
	}
	for i := range w {
		if i == 0 {
			continue
		}
		if i > maxLineBytes {
			return cut()
		}
		if wd, _ := r.pdf.MeasureTextWidth(w[:i]); wd > avail {
			return cut()
		}
		end = i
	}
	if wd := r.measureCapped(w); wd <= avail {
		return w, ""
	}
	return cut()
}

// maxLineBytes is more text than any line holds: at the smallest size used,
// a column fits a few hundred characters.
const maxLineBytes = 4096

// measureCapped is w's width, or +Inf for text longer than maxLineBytes,
// which cannot fit a line and is not worth measuring.
func (r *renderer) measureCapped(w string) float64 {
	if len(w) > maxLineBytes {
		return math.Inf(1)
	}
	wd, _ := r.pdf.MeasureTextWidth(w)
	return wd
}

// code prints preformatted text line by line in the monospace font, breaking
// lines that are wider than the column.
func (r *renderer) code(runs []run, indent float64) error {
	const size = 8.5
	lineH := size * 1.4
	if err := r.setFont("mono", size); err != nil {
		return err
	}
	var text strings.Builder
	for _, rn := range runs {
		text.WriteString(rn.text)
	}
	x0 := margin + indent + 6
	width := contentW - indent - 6
	for _, ln := range strings.Split(strings.Trim(text.String(), "\n"), "\n") {
		ln = strings.TrimRight(ln, " ")
		for {
			head, rest := ln, ""
			if r.measureCapped(ln) > width {
				head, rest = r.fit(ln, width, true)
			}
			if err := r.space(lineH); err != nil {
				return err
			}
			if err := r.setFont("mono", size); err != nil {
				return err
			}
			if strings.TrimSpace(head) != "" {
				r.pdf.SetXY(x0, r.y)
				if err := r.pdf.Cell(nil, head); err != nil {
					return err
				}
			}
			r.y += lineH
			if rest == "" {
				break
			}
			ln = rest
		}
	}
	r.y += size * 0.6
	return nil
}

// image places a picture at its natural size (72 px to the inch, as a
// browser shows it at 100%) or smaller, never wider than the column or taller
// than most of a page.
func (r *renderer) image(p *picture, indent float64) error {
	if p == nil {
		return nil
	}
	maxW := contentW - indent
	maxH := (pageH - 2*margin) * 0.7
	w, h := float64(p.w)*0.75, float64(p.h)*0.75
	if w > maxW {
		h, w = h*maxW/w, maxW
	}
	if h > maxH {
		w, h = w*maxH/h, maxH
	}
	if err := r.space(h + 8); err != nil {
		return err
	}
	holder, err := gopdf.ImageHolderByBytes(p.jpeg)
	if err != nil {
		return nil // a picture that will not place is left out, not fatal
	}
	if err := r.pdf.ImageByHolder(holder, margin+indent, r.y, &gopdf.Rect{W: w, H: h}); err != nil {
		return nil
	}
	r.y += h + 8
	return nil
}
