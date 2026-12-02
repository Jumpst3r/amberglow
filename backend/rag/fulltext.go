package rag

import (
	"fmt"
	"strings"
)

// ExtractPagesText runs pdftotext over the first maxPages pages of a PDF (all
// pages when maxPages <= 0) and returns the text with a "[Page N]" marker ahead
// of each page, so a model reading it can point the reader back to a page.
//
// Unlike ExtractFullText this keeps the document as-is: no boilerplate
// stripping, paragraph fusing or section tracking. It exists for callers that
// hand the whole paper to a model rather than chunking it for retrieval.
//
// Returns ErrScannedPDF when the pages yield no extractable text.
func ExtractPagesText(path string, maxPages int) (string, error) {
	var extra []string
	if maxPages > 0 {
		extra = append(extra, "-l", fmt.Sprint(maxPages))
	}
	out, err := runPdftotext(path, extra...)
	if err != nil {
		return "", err
	}
	return FormatPagesText(out)
}

// FormatPagesText is ExtractPagesText over pdftotext output the caller already
// has: every page in raw gets its "[Page N]" marker.
func FormatPagesText(raw string) (string, error) {
	out := sanitizeUTF8(raw)
	if countNonWhitespace(out) == 0 {
		return "", ErrScannedPDF
	}

	var b strings.Builder
	// pdftotext ends every page with a form feed, so the last split is empty.
	for i, page := range strings.Split(out, "\f") {
		page = strings.TrimSpace(page)
		if page == "" {
			continue
		}
		fmt.Fprintf(&b, "[Page %d]\n%s\n\n", i+1, page)
	}
	return strings.TrimSpace(b.String()), nil
}
