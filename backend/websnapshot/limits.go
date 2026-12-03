package websnapshot

import "time"

// Limits bound what one snapshot may cost. The defaults comfortably fit the
// SingleFile snapshots Zotero 7 writes (one HTML file with its images inlined
// as data: URIs, commonly a few MB and occasionally 20+) while stopping a
// crafted file well before it hurts the worker.
type Limits struct {
	// MaxHTMLBytes is the largest snapshot file read at all.
	MaxHTMLBytes int64
	// MaxNodes caps the parsed DOM, so a page of millions of empty elements
	// is refused rather than walked.
	MaxNodes int
	// MaxTextBytes caps the extracted text; the rest of the page is dropped
	// and the PDF says it was cut short.
	MaxTextBytes int
	// MaxImages, MaxImageBytes (one image, encoded) and MaxTotalImageBytes
	// (all of them) bound the images read; MaxImagePixels and MaxImageSide
	// bound what one image may decode to, checked from its header first.
	MaxImages          int
	MaxImageBytes      int64
	MaxTotalImageBytes int64
	MaxImagePixels     int
	MaxImageSide       int
	// MaxTotalPixels bounds the decoding work across all of a page's images.
	MaxTotalPixels int
	// MaxPages caps the PDF.
	MaxPages int
	// Timeout is the wall clock the child gets before it is killed.
	Timeout time.Duration
}

// DefaultLimits are what imports run with.
var DefaultLimits = Limits{
	MaxHTMLBytes:       40 << 20,
	MaxNodes:           400_000,
	MaxTextBytes:       4 << 20,
	MaxImages:          80,
	MaxImageBytes:      12 << 20,
	MaxTotalImageBytes: 60 << 20,
	MaxImagePixels:     30_000_000,
	MaxImageSide:       12_000,
	MaxTotalPixels:     150_000_000,
	MaxPages:           400,
	Timeout:            90 * time.Second,
}
