// Package pdfinspect keeps PDF parsing out of the API tier.
//
// The API is internet-facing and holds every production secret. Before this
// package it ran pdfinfo and pdftotext itself on uploads, URL imports,
// extension imports, MCP uploads and paper chat, so a memory-safety bug in
// Poppler was one request away from the process that signs sessions
// (SECURITY_REVIEW.md, F1 fix item 1).
//
// The API now hands the PDF to the ingestion worker, which already parses
// every PDF for ingestion, over the worker's internal ingress. The endpoint is
// a pure function of the bytes in the request: it reads no blob, no database
// row and no file the caller names, so being able to call it grants nothing a
// caller could not do with its own copy of poppler. What comes back is the
// page count and pdftotext's output for the first pages, and the API does all
// of its interpretation (scanned-PDF check, first-page text, paper-chat text)
// on that text.
//
// Inspect parses in-process only when PDF_INSPECT_LOCAL=1 is set and no worker
// URL is configured, for running the API alone during development. Otherwise
// an API without INGESTION_WORKER_URL refuses rather than quietly parsing.
package pdfinspect

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Jumpst3r/amberglow/backend/parserexec"
)

// Path is where the worker serves inspections.
const Path = "/internal/pdf/inspect"

// MaxPDFBytes is the largest PDF the endpoint accepts: the upload ceiling.
const MaxPDFBytes = 200 << 20

// MaxPages is the most pages of text one inspection returns. Paper chat, the
// largest caller, reads 30.
const MaxPages = 50

// maxResponseBytes bounds what the client reads back. Fifty pages of text are
// a few hundred kilobytes; this is only a backstop against a broken peer.
const maxResponseBytes = 32 << 20

// parseTimeout bounds the parsers for one inspection, matching the in-process
// pdftotext timeout it replaces.
const parseTimeout = 60 * time.Second

// defaultRequestTimeout bounds a whole remote inspection when the caller's
// context has no deadline: a cold worker start, the upload, and the parse.
const defaultRequestTimeout = 3 * time.Minute

// ErrUnavailable means no way to inspect a PDF is configured.
var ErrUnavailable = errors.New("PDF inspection is not configured (set INGESTION_WORKER_URL)")

// Result is what one inspection learns about a PDF.
type Result struct {
	// PageCount is pdfinfo's page count, or 0 when pdfinfo could not read it.
	PageCount int `json:"page_count"`
	// Text is pdftotext's output for the first pages asked for, each page
	// ended by a form feed. Empty when TextError is set.
	Text string `json:"text"`
	// TextError is set when pdftotext failed on the file.
	TextError string `json:"text_error,omitempty"`
	// Info is the PDF's document information (Title, Author, CreationDate,
	// …; see parserexec.PDFInfo). Absent from an older worker's answer.
	Info map[string]string `json:"info,omitempty"`
	// LastPage is pdftotext's output for the last page, asked for with
	// WithLastPage, when the PDF is longer than the pages Text covers. A
	// book's ISBN is often on its back cover, a report's imprint at its end.
	LastPage string `json:"last_page,omitempty"`
}

// Option adjusts an inspection.
type Option func(*options)

type options struct {
	lastPage bool
}

// WithLastPage also returns the text of the PDF's last page (Result.LastPage).
func WithLastPage() Option { return func(o *options) { o.lastPage = true } }

// TextErr returns pdftotext's failure as an error, or nil.
func (r Result) TextErr() error {
	if r.TextError == "" {
		return nil
	}
	return errors.New(r.TextError)
}

func workerURL() string {
	return strings.TrimRight(strings.TrimSpace(os.Getenv("INGESTION_WORKER_URL")), "/")
}

func localAllowed() bool { return os.Getenv("PDF_INSPECT_LOCAL") == "1" }

// Mode describes how this process inspects PDFs, for its startup log.
func Mode() string {
	switch {
	case workerURL() != "":
		return "remote (ingestion worker)"
	case localAllowed():
		return "in-process (PDF_INSPECT_LOCAL=1, development only)"
	default:
		return "unavailable"
	}
}

var client = &http.Client{
	// The worker is addressed by a fixed internal URL; a redirect would only
	// ever mean something is wrong.
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// Inspect returns the page count of the PDF at path and the text of its first
// pages (at least 1, at most MaxPages). An error means the inspection could
// not be done at all; a PDF pdftotext rejects comes back as Result.TextError.
func Inspect(ctx context.Context, path string, pages int, opts ...Option) (Result, error) {
	pages = clampPages(pages)
	var o options
	for _, opt := range opts {
		opt(&o)
	}
	if base := workerURL(); base != "" {
		return inspectRemote(ctx, base, path, pages, o.lastPage)
	}
	if localAllowed() {
		return inspectFile(ctx, path, pages, o.lastPage), nil
	}
	return Result{}, ErrUnavailable
}

func clampPages(pages int) int {
	if pages < 1 {
		return 1
	}
	if pages > MaxPages {
		return MaxPages
	}
	return pages
}

func inspectRemote(ctx context.Context, base, path string, pages int, lastPage bool) (Result, error) {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, defaultRequestTimeout)
		defer cancel()
	}
	f, err := os.Open(path)
	if err != nil {
		return Result{}, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return Result{}, err
	}
	if fi.Size() > MaxPDFBytes {
		return Result{}, fmt.Errorf("PDF is %d bytes, over the %d byte inspection limit", fi.Size(), MaxPDFBytes)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		base+Path+"?pages="+strconv.Itoa(pages)+lastPageParam(lastPage), f)
	if err != nil {
		return Result{}, err
	}
	req.ContentLength = fi.Size()
	req.Header.Set("Content-Type", "application/pdf")

	resp, err := client.Do(req)
	if err != nil {
		return Result{}, fmt.Errorf("inspect PDF: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return Result{}, fmt.Errorf("inspect PDF: read response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return Result{}, fmt.Errorf("inspect PDF: worker answered %d: %s",
			resp.StatusCode, strings.TrimSpace(string(truncate(body, 200))))
	}
	if len(body) > maxResponseBytes {
		return Result{}, errors.New("inspect PDF: response too large")
	}
	var res Result
	if err := json.Unmarshal(body, &res); err != nil {
		return Result{}, fmt.Errorf("inspect PDF: decode response: %w", err)
	}
	return res, nil
}

func truncate(b []byte, n int) []byte {
	if len(b) > n {
		b = b[:n]
	}
	return bytes.ToValidUTF8(b, nil)
}

// inspectFile runs the parsers. It is only ever called in the worker, or in a
// development API that opted in with PDF_INSPECT_LOCAL=1.
func inspectFile(ctx context.Context, path string, pages int, lastPage bool) Result {
	ctx, cancel := context.WithTimeout(ctx, parseTimeout)
	defer cancel()
	pageCount, info := parserexec.PDFInfo(ctx, path)
	res := Result{PageCount: pageCount, Info: info}
	out, err := parserexec.Output(ctx, "pdftotext", "-f", "1", "-l", strconv.Itoa(pages), path, "-")
	if err != nil {
		res.TextError = "pdftotext: " + err.Error()
		return res
	}
	res.Text = string(out)
	if lastPage && pageCount > pages {
		n := strconv.Itoa(pageCount)
		// Best effort: the first pages are what callers depend on.
		if last, err := parserexec.Output(ctx, "pdftotext", "-f", n, "-l", n, path, "-"); err == nil {
			res.LastPage = string(last)
		}
	}
	return res
}

func lastPageParam(lastPage bool) string {
	if lastPage {
		return "&last=1"
	}
	return ""
}
