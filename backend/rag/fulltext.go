package rag

import (
	"fmt"
	"strings"
)

// FormatPagesText formats pdftotext output for a model that reads the whole
// paper: each page gets a "[Page N]" marker so the model can cite pages. The
// text is kept as-is (no boilerplate stripping or paragraph fusing). Returns
// ErrScannedPDF when raw has no extractable text.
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
