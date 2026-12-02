package rag

import (
	"context"
	"fmt"
	"github.com/Jumpst3r/amberglow/backend/staging"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Jumpst3r/amberglow/backend/blob"
	"github.com/Jumpst3r/amberglow/backend/parserexec"
)

// thumbnailWidthPx is the rendered width of the first-page preview shown on the
// public share landing page. ~480px keeps the title block legible while the PNG
// stays small (~100-200 KB) — it is served to unauthenticated visitors, so we
// deliberately render a low-res page image rather than expose the full PDF.
const thumbnailWidthPx = 480

// thumbnailTimeout bounds pdftoppm. Rendering a single page is sub-second even
// for large PDFs; the cap only guards against pathological inputs.
const thumbnailTimeout = 30 * time.Second

// GenerateAndStoreThumbnail renders page 1 of the PDF at pdfPath to a small PNG
// (via poppler's pdftoppm, already present in the worker image) and uploads it
// to blob storage as ThumbnailBlobName(docID).
//
// It is best-effort by contract: when blob storage is disabled (dev) it is a
// no-op returning nil, and every other failure is returned for the caller to
// log without aborting ingestion. The share landing page falls back to a
// metadata facsimile whenever the thumbnail blob is absent.
func GenerateAndStoreThumbnail(docID, pdfPath string) error {
	if !blob.Enabled() {
		return nil // dev / no blob backend — share page uses the facsimile fallback
	}
	if docID == "" || pdfPath == "" {
		return fmt.Errorf("thumbnail: missing docID or pdfPath")
	}

	tmpDir, err := staging.MkdirTemp("thumb-")
	if err != nil {
		return fmt.Errorf("thumbnail tempdir: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	// pdftoppm writes "<prefix>.png" when -singlefile is set (no -NN suffix).
	prefix := filepath.Join(tmpDir, "p1")
	ctx, cancel := context.WithTimeout(context.Background(), thumbnailTimeout)
	defer cancel()
	// A thumbnail is one scaled-down page, so the tighter-than-default output
	// cap is the honest bound on what pdftoppm should ever write here.
	// tmpDir is the one place the sandboxed pdftoppm may write.
	limits := parserexec.Limits{OutputBytes: 64 << 20, WritableDirs: []string{tmpDir}}
	if out, err := parserexec.Run(ctx, limits, "pdftoppm",
		"-png", "-singlefile",
		"-f", "1", "-l", "1",
		"-scale-to-x", fmt.Sprintf("%d", thumbnailWidthPx),
		"-scale-to-y", "-1", // -1 = preserve aspect ratio from the x dimension
		pdfPath, prefix,
	); err != nil {
		return fmt.Errorf("pdftoppm: %w (%s)", err, strings.TrimSpace(string(out)))
	}

	if err := blob.UploadFromFile(blob.ThumbnailBlobName(docID), prefix+".png"); err != nil {
		return fmt.Errorf("upload thumbnail: %w", err)
	}
	return nil
}
