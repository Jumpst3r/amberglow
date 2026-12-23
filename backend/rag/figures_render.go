package rag

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/draw"
	"image/jpeg"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/Jumpst3r/amberglow/backend/parserexec"
)

const (
	// inkDPI is enough to see where a page is printed.
	inkDPI = 100
	// inkDarkBelow is the grey level (0 black, 255 white) that counts as
	// printed: pale plot backgrounds do, paper grain does not.
	inkDarkBelow = 235
	// figureDPI is the resolution items are stored at, lowered so that no
	// image is wider or taller than maxFigurePixels.
	figureDPI       = 200
	maxFigurePixels = 1800
	// maxFiguresPerDocument bounds a thesis or a proceedings volume.
	maxFiguresPerDocument = 150
	// jpegWorthBytes is the PNG size past which a JPEG is tried: line art
	// is smaller and sharper as PNG, photographs are not.
	jpegWorthBytes = 200 << 10
	jpegQuality    = 85
	// maxFigurePagePoints is the longest page side that is rendered
	// (a poster is about 3400); a crafted page can claim any size.
	maxFigurePagePoints = 5000
	// figureStepTimeout bounds one poppler call.
	figureStepTimeout = 60 * time.Second
)

// ExtractedFigure is a detected figure or table with its image.
type ExtractedFigure struct {
	Key, Kind, Label, Caption string
	Page                      int
	Box                       [4]float64 // x0, y0, x1, y1 in PDF points, origin top left
	Body                      string
	Mentions                  []string
	Image                     []byte
	ContentType               string
	Width, Height             int
}

// ExtractFigures finds a PDF's figures and tables and renders each one. It
// runs poppler over the file, so only the worker may call it. An item that
// does not render is left out; an error means the file could not be read.
func ExtractFigures(ctx context.Context, pdfPath string) ([]ExtractedFigure, error) {
	raw, err := runPdftotext(pdfPath, "-bbox-layout")
	if err != nil {
		return nil, err
	}
	pages, err := parseBboxLayout(raw)
	if err != nil {
		return nil, err
	}
	items := detectFigures(pages, func(page int) (*pageInk, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if math.Max(pages[page].Width, pages[page].Height) > maxFigurePagePoints {
			return nil, fmt.Errorf("page %d is too large to render", page+1)
		}
		return renderPageInk(ctx, pdfPath, page+1)
	})
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, nil
	}
	if len(items) > maxFiguresPerDocument {
		items = items[:maxFiguresPerDocument]
	}

	stripRecurringEdgeBlocks(pages)
	texts := make([]string, len(pages))
	for i, p := range pages {
		texts[i], _ = renderBboxPage(p)
	}
	attachMentions(items, texts)

	out := make([]ExtractedFigure, 0, len(items))
	for _, it := range items {
		f, err := renderFigure(ctx, pdfPath, it)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			continue
		}
		out = append(out, f)
	}
	return out, nil
}

// renderPageInk renders one page (1-based) in grey and reduces it to its ink.
func renderPageInk(ctx context.Context, pdfPath string, page int) (*pageInk, error) {
	ctx, cancel := context.WithTimeout(ctx, figureStepTimeout)
	defer cancel()
	n := strconv.Itoa(page)
	out, err := parserexec.OutputWithLimits(ctx, parserexec.Limits{StdoutBytes: 64 << 20}, "pdftoppm",
		"-r", strconv.Itoa(inkDPI), "-f", n, "-l", n, "-hide-annotations", "-gray", pdfPath)
	if err != nil {
		return nil, fmt.Errorf("render page %d: %w", page, err)
	}
	return parsePGM(out)
}

// parsePGM reads the binary greyscale image pdftoppm writes ("P5").
func parsePGM(b []byte) (*pageInk, error) {
	var w, h, maxVal int
	r := bytes.NewReader(b)
	if _, err := fmt.Fscanf(r, "P5\n%d %d\n%d\n", &w, &h, &maxVal); err != nil {
		return nil, fmt.Errorf("read page image: %w", err)
	}
	px := b[len(b)-r.Len():]
	if w <= 0 || h <= 0 || maxVal != 255 || len(px)/w < h {
		return nil, fmt.Errorf("read page image: %dx%d with %d bytes", w, h, len(px))
	}
	p := &pageInk{w: w, h: h, scale: inkDPI / 72.0, dark: make([]bool, w*h)}
	for i := range p.dark {
		p.dark[i] = px[i] < inkDarkBelow
	}
	return p, nil
}

// renderFigure renders one item's area of its page.
func renderFigure(ctx context.Context, pdfPath string, it figureItem) (ExtractedFigure, error) {
	box := it.Box
	dpi := math.Min(figureDPI, maxFigurePixels*72/math.Max(box.width(), box.height()))
	dpi = math.Floor(dpi)
	px := func(points float64) string { return strconv.Itoa(int(math.Round(points * dpi / 72))) }
	n := strconv.Itoa(it.Page)
	ctx, cancel := context.WithTimeout(ctx, figureStepTimeout)
	defer cancel()
	raw, err := parserexec.OutputWithLimits(ctx, parserexec.Limits{StdoutBytes: 64 << 20}, "pdftoppm",
		"-r", strconv.Itoa(int(dpi)), "-f", n, "-l", n,
		"-x", px(box.X0), "-y", px(box.Y0), "-W", px(box.width()), "-H", px(box.height()),
		"-hide-annotations", "-png", pdfPath) // without the boxes some PDFs draw around links
	if err != nil {
		return ExtractedFigure{}, fmt.Errorf("render %s: %w", it.Key, err)
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return ExtractedFigure{}, fmt.Errorf("read %s: %w", it.Key, err)
	}
	if cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 2*maxFigurePixels || cfg.Height > 2*maxFigurePixels {
		return ExtractedFigure{}, fmt.Errorf("read %s: %dx%d pixels", it.Key, cfg.Width, cfg.Height)
	}
	img, contentType := raw, "image/png"
	if len(raw) > jpegWorthBytes {
		if j := asJPEG(raw); j != nil && len(j) < len(raw)*6/10 {
			img, contentType = j, "image/jpeg"
		}
	}
	return ExtractedFigure{
		Key: it.Key, Kind: it.Kind, Label: it.Label, Caption: it.Caption, Page: it.Page,
		Box:  [4]float64{box.X0, box.Y0, box.X1, box.Y1},
		Body: it.Body, Mentions: it.Mention,
		Image: img, ContentType: contentType, Width: cfg.Width, Height: cfg.Height,
	}, nil
}

// asJPEG re-encodes a PNG on white, nil when it cannot.
func asJPEG(raw []byte) []byte {
	src, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil
	}
	dst := image.NewRGBA(src.Bounds())
	draw.Draw(dst, dst.Bounds(), image.White, image.Point{}, draw.Src)
	draw.Draw(dst, dst.Bounds(), src, src.Bounds().Min, draw.Over)
	var out bytes.Buffer
	if err := jpeg.Encode(&out, dst, &jpeg.Options{Quality: jpegQuality}); err != nil {
		return nil
	}
	return out.Bytes()
}

// WriteFiguresDebug writes a PDF's figures into dir, for the pdfchunk dev
// tool.
func WriteFiguresDebug(pdfPath, dir string) ([]ExtractedFigure, error) {
	figs, err := ExtractFigures(context.Background(), pdfPath)
	if err != nil {
		return nil, err
	}
	for i := range figs {
		if err := os.WriteFile(filepath.Join(dir, figs[i].Key), figs[i].Image, 0o644); err != nil {
			return nil, err
		}
		figs[i].Image = nil
	}
	return figs, nil
}
