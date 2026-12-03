package websnapshot

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	_ "image/gif" // decoders registered for image.Decode
	"image/jpeg"
	_ "image/png"
	"io"
	"net/url"
	"os"
	"strings"

	"github.com/Jumpst3r/amberglow/backend/safearchive"
)

// picture is an image ready to place: re-encoded as a JPEG by this package,
// so none of the page author's bytes reach the PDF or poppler.
type picture struct {
	jpeg []byte
	w, h int
}

// maxPlacedWidth is the widest an image is kept, in pixels. A4 at 150 dpi is
// about 1250 px across the text column; more only makes the PDF bigger.
const maxPlacedWidth = 1400

// minImageSide drops spacers, tracking pixels and icons.
const minImageSide = 24

type imageLoader struct {
	baseDir string
	lim     Limits
	count   int
	bytes   int64
	pixels  int
}

func newImageLoader(baseDir string, lim Limits) *imageLoader {
	return &imageLoader{baseDir: baseDir, lim: lim}
}

// load returns the picture an <img src> names, or nil when it is not one
// this package may read: anything but a data: URI or a relative path inside
// the snapshot's directory, or anything over the limits.
func (l *imageLoader) load(src string) *picture {
	if l.count >= l.lim.MaxImages || l.bytes >= l.lim.MaxTotalImageBytes {
		return nil
	}
	data := l.read(strings.TrimSpace(src))
	if data == nil {
		return nil
	}
	l.bytes += int64(len(data))
	if l.bytes > l.lim.MaxTotalImageBytes {
		return nil
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || l.pixels+cfg.Width*cfg.Height > l.lim.MaxTotalPixels {
		return nil
	}
	l.pixels += cfg.Width * cfg.Height
	pic := decodePicture(data, l.lim)
	if pic != nil {
		l.count++
	}
	return pic
}

// read returns the encoded bytes of src. Nothing here can open a connection:
// a reference with a scheme other than data:, a host, or an absolute path is
// refused before anything is resolved.
func (l *imageLoader) read(src string) []byte {
	if src == "" || strings.ContainsRune(src, 0) {
		return nil
	}
	if len(src) > 5 && strings.EqualFold(src[:5], "data:") {
		return decodeDataURI(src[5:], l.lim.MaxImageBytes)
	}
	if l.baseDir == "" || strings.HasPrefix(src, "/") || strings.HasPrefix(src, `\`) || strings.Contains(src, `\`) {
		return nil
	}
	u, err := url.Parse(src)
	if err != nil || u.Scheme != "" || u.Host != "" || u.Opaque != "" || u.Path == "" {
		return nil
	}
	path := safearchive.SafeJoin(l.baseDir, u.Path)
	if path == "" {
		return nil
	}
	fi, err := os.Lstat(path)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > l.lim.MaxImageBytes {
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, l.lim.MaxImageBytes+1))
	if err != nil || int64(len(data)) > l.lim.MaxImageBytes {
		return nil
	}
	return data
}

// decodeDataURI decodes the part of a data: URI after the scheme, for the
// raster types this package decodes. Only base64 payloads are taken; raster
// images are never percent-encoded in practice.
func decodeDataURI(rest string, maxBytes int64) []byte {
	comma := strings.IndexByte(rest, ',')
	if comma < 0 || comma > 200 {
		return nil
	}
	meta := strings.ToLower(strings.ReplaceAll(rest[:comma], " ", ""))
	if !strings.HasSuffix(meta, ";base64") {
		return nil
	}
	switch strings.TrimSuffix(meta, ";base64") {
	case "image/png", "image/jpeg", "image/jpg", "image/gif":
	default:
		return nil
	}
	payload := rest[comma+1:]
	if int64(len(payload)) > int64(base64.StdEncoding.EncodedLen(int(maxBytes)))+4096 {
		return nil
	}
	payload = strings.Map(func(r rune) rune {
		if r == ' ' || r == '\n' || r == '\r' || r == '\t' {
			return -1
		}
		return r
	}, payload)
	if p, err := url.PathUnescape(payload); err == nil {
		payload = p // %2B and friends from pages that escaped the payload
	}
	data, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		data, err = base64.RawStdEncoding.DecodeString(strings.TrimRight(payload, "="))
		if err != nil {
			return nil
		}
	}
	if int64(len(data)) > maxBytes {
		return nil
	}
	return data
}

// decodePicture decodes a PNG, JPEG or GIF after checking from its header
// that it decodes to a sane size (a decompression bomb claims a huge canvas
// in a few bytes), scales it to the text column and re-encodes it.
func decodePicture(data []byte, lim Limits) *picture {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	switch format {
	case "png", "jpeg", "gif":
	default:
		return nil
	}
	if cfg.Width < minImageSide || cfg.Height < minImageSide ||
		cfg.Width > lim.MaxImageSide || cfg.Height > lim.MaxImageSide ||
		cfg.Width*cfg.Height > lim.MaxImagePixels {
		return nil
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	flat := flatten(img)
	var out bytes.Buffer
	if err := jpeg.Encode(&out, flat, &jpeg.Options{Quality: 82}); err != nil {
		return nil
	}
	b := flat.Bounds()
	return &picture{jpeg: out.Bytes(), w: b.Dx(), h: b.Dy()}
}

// flatten draws img onto white (JPEG has no transparency) at no more than
// maxPlacedWidth pixels across, averaging the source pixels each output
// pixel covers.
func flatten(img image.Image) *image.RGBA {
	sb := img.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	dw, dh := sw, sh
	if sw > maxPlacedWidth {
		dw = maxPlacedWidth
		dh = max(1, sh*maxPlacedWidth/sw)
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for y := 0; y < dh; y++ {
		y0 := sb.Min.Y + y*sh/dh
		y1 := max(y0+1, sb.Min.Y+(y+1)*sh/dh)
		for x := 0; x < dw; x++ {
			x0 := sb.Min.X + x*sw/dw
			x1 := max(x0+1, sb.Min.X+(x+1)*sw/dw)
			var r, g, bl, n uint64
			for sy := y0; sy < y1; sy++ {
				for sx := x0; sx < x1; sx++ {
					cr, cg, cb, ca := img.At(sx, sy).RGBA()
					// Composite the premultiplied colour over white.
					r += uint64(cr + (0xffff - ca))
					g += uint64(cg + (0xffff - ca))
					bl += uint64(cb + (0xffff - ca))
					n++
				}
			}
			dst.SetRGBA(x, y, color.RGBA{uint8(r / n >> 8), uint8(g / n >> 8), uint8(bl / n >> 8), 0xff})
		}
	}
	return dst
}
