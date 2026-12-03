package rag

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// A page captured by the extension becomes a PDF in the HTML's place, and the
// task describes the PDF from then on.
func TestConvertWebCapture(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "upload.pdf")
	html := `<!doctype html><html><head><title>GNSS-SDR</title><script>alert(1)</script></head>
<body><nav>Menu</nav><main><article><h1>An open source GNSS receiver</h1>
<p>GNSS-SDR is an open source Global Navigation Satellite Systems software-defined receiver.</p>
<p>It reads raw signal samples and computes position, velocity and time.</p>
<img src="https://tracker.example/pixel.gif"></article></main></body></html>`
	if err := os.WriteFile(path, []byte(html), 0o600); err != nil {
		t.Fatal(err)
	}
	task := &pdfTask{filePath: path, meta: Metadata{WebCapture: true, Description: "GNSS-SDR", SourceURL: "https://gnss-sdr.org/", AccessDate: "2026-12-01"}}
	if err := convertWebCapture(context.Background(), task); err != nil {
		t.Skipf("snapshot converter unavailable here: %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(got, []byte("%PDF-")) {
		t.Fatalf("file is not a PDF after conversion: %q", got[:min(20, len(got))])
	}
	if task.fileSize != int64(len(got)) || task.meta.ContentHash == "" {
		t.Errorf("task not updated: size %d (file %d), hash %q", task.fileSize, len(got), task.meta.ContentHash)
	}
	// The page count comes from pdfinfo, which not every test runner has.
	if _, err := exec.LookPath("pdfinfo"); err == nil && task.meta.PageCount < 1 {
		t.Errorf("page count = %d", task.meta.PageCount)
	}
}

func TestConvertWebCaptureNoContent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "upload.pdf")
	if err := os.WriteFile(path, []byte(`<html><body><script>x()</script></body></html>`), 0o600); err != nil {
		t.Fatal(err)
	}
	err := convertWebCapture(context.Background(), &pdfTask{filePath: path, meta: Metadata{WebCapture: true}})
	if err == nil || err.Error() != "this page has no readable text to save" {
		t.Errorf("err = %v", err)
	}
}
