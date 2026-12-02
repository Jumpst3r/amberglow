package pdfinspect

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// testPDF builds a minimal valid PDF with one line of text per page.
func testPDF(pages ...string) []byte {
	var b bytes.Buffer
	var offsets []int
	obj := func(body string) {
		offsets = append(offsets, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", len(offsets), body)
	}
	b.WriteString("%PDF-1.4\n")
	n := len(pages)
	// 1: catalog, 2: pages, 3: font, then a page and a content stream each.
	obj("<< /Type /Catalog /Pages 2 0 R >>")
	kids := make([]string, n)
	for i := range pages {
		kids[i] = fmt.Sprintf("%d 0 R", 4+2*i)
	}
	obj(fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), n))
	obj("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>")
	for i, text := range pages {
		obj(fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 3 0 R >> >> /Contents %d 0 R >>", 5+2*i))
		stream := fmt.Sprintf("BT /F1 12 Tf 72 720 Td (%s) Tj ET", text)
		obj(fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(stream), stream))
	}
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(offsets)+1)
	for _, off := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets)+1, xref)
	return b.Bytes()
}

func requirePoppler(t *testing.T) {
	t.Helper()
	for _, bin := range []string{"pdftotext", "pdfinfo"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Skipf("%s not installed", bin)
		}
	}
}

func writePDF(t *testing.T, data []byte) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "in.pdf")
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestInspectRemoteRoundTrip(t *testing.T) {
	requirePoppler(t)
	srv := httptest.NewServer(Handler())
	defer srv.Close()
	t.Setenv("INGESTION_WORKER_URL", srv.URL)
	t.Setenv("PDF_INSPECT_LOCAL", "")

	path := writePDF(t, testPDF("First page title", "Second page body", "Third page"))
	res, err := Inspect(context.Background(), path, 2)
	if err != nil {
		t.Fatalf("Inspect: %v", err)
	}
	if res.PageCount != 3 {
		t.Errorf("PageCount = %d, want 3", res.PageCount)
	}
	if res.TextErr() != nil {
		t.Fatalf("TextErr = %v", res.TextErr())
	}
	pages := strings.Split(res.Text, "\f")
	if !strings.Contains(pages[0], "First page title") || !strings.Contains(pages[1], "Second page body") {
		t.Errorf("unexpected text %q", res.Text)
	}
	if strings.Contains(res.Text, "Third page") {
		t.Errorf("asked for 2 pages, got the third: %q", res.Text)
	}
}

func TestInspectRemoteReportsUnparseablePDF(t *testing.T) {
	requirePoppler(t)
	srv := httptest.NewServer(Handler())
	defer srv.Close()
	t.Setenv("INGESTION_WORKER_URL", srv.URL)

	res, err := Inspect(context.Background(), writePDF(t, []byte("not a pdf")), 1)
	if err != nil {
		t.Fatalf("a bad PDF is a result, not a transport error: %v", err)
	}
	if res.TextErr() == nil || res.PageCount != 0 {
		t.Errorf("got %+v, want a text error and no page count", res)
	}
}

func TestInspectWithoutWorkerRefuses(t *testing.T) {
	t.Setenv("INGESTION_WORKER_URL", "")
	t.Setenv("PDF_INSPECT_LOCAL", "")
	_, err := Inspect(context.Background(), writePDF(t, testPDF("x")), 1)
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err = %v, want ErrUnavailable", err)
	}
	if Mode() != "unavailable" {
		t.Errorf("Mode() = %q", Mode())
	}
}

func TestInspectLocalOptIn(t *testing.T) {
	requirePoppler(t)
	t.Setenv("INGESTION_WORKER_URL", "")
	t.Setenv("PDF_INSPECT_LOCAL", "1")
	res, err := Inspect(context.Background(), writePDF(t, testPDF("Local text")), 1)
	if err != nil || res.PageCount != 1 || !strings.Contains(res.Text, "Local text") {
		t.Fatalf("got %+v, %v", res, err)
	}
}

func TestInspectRemoteWorkerError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer srv.Close()
	t.Setenv("INGESTION_WORKER_URL", srv.URL)
	if _, err := Inspect(context.Background(), writePDF(t, testPDF("x")), 1); err == nil {
		t.Fatal("want an error when the worker fails")
	}
}

func TestHandlerRejects(t *testing.T) {
	h := Handler()
	cases := []struct {
		name   string
		req    *http.Request
		status int
	}{
		{"GET", httptest.NewRequest(http.MethodGet, Path, nil), http.StatusMethodNotAllowed},
		{"pages zero", httptest.NewRequest(http.MethodPost, Path+"?pages=0", strings.NewReader("x")), http.StatusBadRequest},
		{"pages too many", httptest.NewRequest(http.MethodPost, fmt.Sprintf("%s?pages=%d", Path, MaxPages+1), strings.NewReader("x")), http.StatusBadRequest},
		{"declared too large", func() *http.Request {
			r := httptest.NewRequest(http.MethodPost, Path, strings.NewReader("x"))
			r.ContentLength = MaxPDFBytes + 1
			return r
		}(), http.StatusRequestEntityTooLarge},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, tc.req)
			if w.Code != tc.status {
				t.Errorf("status = %d, want %d", w.Code, tc.status)
			}
		})
	}
}

func TestHandlerResponseShape(t *testing.T) {
	requirePoppler(t)
	w := httptest.NewRecorder()
	h := Handler()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodPost, Path+"?pages=1", bytes.NewReader(testPDF("Shape"))))
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	var res Result
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if res.PageCount != 1 || !strings.Contains(res.Text, "Shape") {
		t.Errorf("got %+v", res)
	}
}

// WithLastPage brings back the last page of a PDF longer than the pages asked
// for, and nothing for one that is not.
func TestInspectLastPage(t *testing.T) {
	requirePoppler(t)
	srv := httptest.NewServer(Handler())
	defer srv.Close()
	t.Setenv("INGESTION_WORKER_URL", srv.URL)
	t.Setenv("PDF_INSPECT_LOCAL", "")

	path := writePDF(t, testPDF("Cover", "Imprint", "Body", "Back cover ISBN 978-0-262-03561-3"))
	res, err := Inspect(context.Background(), path, 2, WithLastPage())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.LastPage, "Back cover") || strings.Contains(res.Text, "Back cover") {
		t.Errorf("text %q, last page %q", res.Text, res.LastPage)
	}
	res, err = Inspect(context.Background(), path, 4, WithLastPage())
	if err != nil {
		t.Fatal(err)
	}
	if res.LastPage != "" {
		t.Errorf("the last page was sent again though Text has it: %q", res.LastPage)
	}
	res, err = Inspect(context.Background(), path, 2)
	if err != nil {
		t.Fatal(err)
	}
	if res.LastPage != "" {
		t.Errorf("a last page nobody asked for: %q", res.LastPage)
	}
}
