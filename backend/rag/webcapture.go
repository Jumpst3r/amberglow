package rag

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Jumpst3r/amberglow/backend/bibgen"
	"github.com/Jumpst3r/amberglow/backend/blob"
	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/jobs"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/parserexec"
	"github.com/Jumpst3r/amberglow/backend/websnapshot"
)

// convertWebCapture turns a web page the browser extension captured (its
// HTML, with the images it could read inlined as data: URIs) into the PDF the
// rest of the pipeline reads. It runs websnapshot's converter: no network, a
// sandboxed child, every input bounded. The PDF replaces the HTML on local
// disk and in blob storage, so the reader, highlights and downloads all see
// the PDF; the task's size, hash and page count are those of the PDF.
func convertWebCapture(ctx context.Context, t *pdfTask) error {
	// A job reclaimed after its capture was converted finds the PDF already
	// in place (locally and in blob storage): convert it again and the
	// converter reads a PDF as HTML.
	if isPDFFile(t.filePath) {
		return measureWebCapturePDF(ctx, t)
	}
	// The converter reads images relative to the page's own directory, so the
	// page gets a directory of its own with nothing else in it.
	dir, err := os.MkdirTemp("", "webcapture-")
	if err != nil {
		return fmt.Errorf("prepare web page: %w", err)
	}
	defer os.RemoveAll(dir)
	htmlPath := filepath.Join(dir, "page.html")
	if err := copyFile(t.filePath, htmlPath); err != nil {
		return fmt.Errorf("prepare web page: %w", err)
	}

	saved := t.meta.AccessDate
	if saved == "" {
		saved = time.Now().UTC().Format("2006-01-02")
	}
	pdfPath, done, err := websnapshot.Convert(ctx, htmlPath, websnapshot.Header{
		Title: t.meta.Description,
		URL:   t.meta.SourceURL,
		Saved: saved,
		By:    "with the Amberglow browser extension",
	})
	if err != nil {
		switch {
		case errors.Is(err, websnapshot.ErrUnsupportedScript):
			return jobs.Public("this page is in a script that can't be converted yet (Latin, Greek and Cyrillic are supported)", nil)
		case errors.Is(err, websnapshot.ErrNoContent):
			return jobs.Public("this page has no readable text to save", nil)
		}
		return jobs.Public("couldn't convert the web page", err)
	}
	defer done()

	if err := copyFile(pdfPath, t.filePath); err != nil {
		return fmt.Errorf("store web page PDF: %w", err)
	}
	if t.meta.BlobName != "" && blob.Enabled() {
		if err := blob.UploadFromFile(t.meta.BlobName, t.filePath); err != nil {
			return fmt.Errorf("store web page PDF: %w", err)
		}
	}

	return measureWebCapturePDF(ctx, t)
}

// measureWebCapturePDF sets the task's size, hash and page count from the
// PDF a capture was turned into.
func measureWebCapturePDF(ctx context.Context, t *pdfTask) error {
	f, err := os.Open(t.filePath)
	if err != nil {
		return err
	}
	h := sha256.New()
	n, err := io.Copy(h, f)
	f.Close()
	if err != nil {
		return err
	}
	t.fileSize = n
	t.meta.FileSizeBytes = n
	t.meta.ContentHash = hex.EncodeToString(h.Sum(nil))
	pcCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	t.meta.PageCount = parserexec.PDFPageCount(pcCtx, t.filePath)
	cancel()
	return nil
}

// isPDFFile reports whether a file starts with the PDF signature.
func isPDFFile(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	head := make([]byte, 5)
	n, _ := io.ReadFull(f, head)
	return n == 5 && string(head) == "%PDF-"
}

func copyFile(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// storeWorkFields records on a freshly inserted row what kind of work it is
// and what goes with that: a web page's site and dates, a report's issuer,
// number and date. A no-op for a row of no known type.
func storeWorkFields(ctx context.Context, jobID string, meta Metadata) {
	recordWorkInference(ctx, jobID, meta)
	if meta.ItemType == "" {
		return
	}
	if err := db.SetDocumentItemType(meta.DocID, meta.ItemType); err != nil {
		logging.Ctx(ctx).Errorf("[job %s] set item type on %s: %v", jobID, meta.DocID, err)
	}
	if meta.WebCapture {
		if err := db.SetDocumentPDFOrigin(meta.DocID, db.PDFOriginWebSnapshot); err != nil {
			logging.Ctx(ctx).Errorf("[job %s] set PDF origin on %s: %v", jobID, meta.DocID, err)
		}
	}
	fields := map[string]string{}
	if v := bibgen.NormalizeAccessDate(meta.AccessDate); v != "" {
		fields["access_date"] = v
	}
	if d := bibgen.ParseDate(meta.PubDate); d.Year > 0 {
		fields["pub_date"] = d.ISO()
		fields["pub_year"] = fmt.Sprint(d.Year)
	}
	if meta.Venue != "" {
		fields["venue"] = meta.Venue
	}
	if meta.Publisher != "" {
		fields["publisher"] = meta.Publisher
	}
	if meta.Number != "" {
		fields["number"] = meta.Number
	}
	if len(fields) > 0 {
		if err := db.UpdateDocumentFields(meta.DocID, fields); err != nil {
			logging.Ctx(ctx).Errorf("[job %s] set work fields on %s: %v", jobID, meta.DocID, err)
		}
	}
	storeInferredCSLFields(ctx, jobID, meta)
}

// fillInferredWork records what the leading pages said about the kind of work
// on a row that already existed (a PDF attached to it): only where the row has
// nothing yet, so what its source or its owner set is kept.
func fillInferredWork(ctx context.Context, jobID string, meta Metadata) {
	recordWorkInference(ctx, jobID, meta)
	if meta.ItemType == "" {
		return
	}
	pubDate, pubYear := "", ""
	if d := bibgen.ParseDate(meta.PubDate); d.Year > 0 {
		pubDate, pubYear = d.ISO(), fmt.Sprint(d.Year)
	}
	if err := db.FillDocumentWork(meta.DocID, meta.ItemType, meta.Publisher, meta.Number, pubDate, pubYear); err != nil {
		logging.Ctx(ctx).Errorf("[job %s] store inferred work type on %s: %v", jobID, meta.DocID, err)
	}
	storeInferredCSLFields(ctx, jobID, meta)
}

// storeInferredCSLFields adds what the leading pages gave beyond the type's
// main facts (a report's genre, a book's ISBN, place and edition, a talk's
// event, a chapter's book and pages) where the row has nothing yet.
func storeInferredCSLFields(ctx context.Context, jobID string, meta Metadata) {
	work, cols := splitWorkExtra(meta)
	if len(work) > 0 {
		if err := db.FillDocumentWorkFields(meta.DocID, work); err != nil {
			logging.Ctx(ctx).Errorf("[job %s] set work fields on %s: %v", jobID, meta.DocID, err)
		}
	}
	if len(cols) > 0 {
		if err := db.FillEmptyDocumentFields(meta.DocID, cols); err != nil {
			logging.Ctx(ctx).Errorf("[job %s] set venue/volume/pages on %s: %v", jobID, meta.DocID, err)
		}
	}
}

// FillInferredFacts stores, on a row typed itemType, the facts a read of its
// pages gave beyond type, issuer, number and date (genre, ISBN, place,
// edition, event, a chapter's book, …), where the row has nothing yet. For
// the metadata backfill, which types rows outside an ingest.
// The facts it fills, and those the caller filled from the same read
// (issuer, number, date), are recorded as read off the pages.
func FillInferredFacts(ctx context.Context, docID, itemType string, m InferredMetadata) {
	meta := Metadata{
		DocID: docID, ItemType: itemType, Publisher: m.Publisher, Number: m.Number, PubDate: m.Date,
		Genre: m.Genre, ISBN: m.ISBN, WorkExtra: m.Extra, WorkInference: db.WorkInferenceOK,
	}
	storeInferredCSLFields(ctx, "backfill", meta)
	markInferredSources(ctx, "backfill", meta)
}

// splitWorkExtra sorts a job's inferred facts into work fields (csl_fields)
// and document columns, dropping any the item type does not have.
func splitWorkExtra(meta Metadata) (work, cols map[string]string) {
	work, cols = map[string]string{}, map[string]string{}
	add := func(k, v string) {
		v = strings.TrimSpace(v)
		if v == "" || !db.TypeHasField(meta.ItemType, k) {
			return
		}
		if _, ok := db.WorkFieldKeys[k]; ok {
			work[k] = v
		} else {
			cols[k] = v
		}
	}
	add("genre", meta.Genre)
	add("ISBN", meta.ISBN)
	for k, v := range meta.WorkExtra {
		add(k, v)
	}
	return work, cols
}

// recordWorkInference stores what came of reading the leading pages, when
// anyone tried.
func recordWorkInference(ctx context.Context, jobID string, meta Metadata) {
	if !db.ValidWorkInference(meta.WorkInference) {
		return
	}
	if err := db.SetDocumentWorkInference(meta.DocID, meta.WorkInference); err != nil {
		logging.Ctx(ctx).Errorf("[job %s] record work inference on %s: %v", jobID, meta.DocID, err)
	}
}

// fillWebPageFacts writes the site and published date the extension read off
// a captured page onto a row that has neither yet: a page first added by its
// address, then captured. What the reader entered is kept.
func fillWebPageFacts(ctx context.Context, jobID string, meta Metadata) {
	doc, err := db.GetDocument(meta.DocID)
	if err != nil || doc == nil {
		return
	}
	fields := map[string]string{}
	if strings.TrimSpace(doc.Venue) == "" && meta.Venue != "" {
		fields["venue"] = meta.Venue
	}
	if doc.PubDate == "" && strings.TrimSpace(doc.PubYear) == "" {
		if d := bibgen.ParseDate(meta.PubDate); d.Year > 0 {
			fields["pub_date"] = d.ISO()
			fields["pub_year"] = fmt.Sprint(d.Year)
		}
	}
	if len(fields) == 0 {
		return
	}
	if err := db.UpdateDocumentFields(meta.DocID, fields); err != nil {
		logging.Ctx(ctx).Errorf("[job %s] fill web page facts on %s: %v", jobID, meta.DocID, err)
	}
}
