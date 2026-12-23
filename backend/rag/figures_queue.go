package rag

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/Jumpst3r/amberglow/backend/blob"
	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/staging"
)

// Reading a paper's figures is its own queue (document_figure_jobs) rather
// than a step of the ingest: a paper is searchable before its figures are
// there, a file that defeats the reader never fails an upload, and papers
// added before figures existed go through the same path (the admin console's
// backfill).

// FiguresVersion is the version of the figure reader. Raise it when a change
// is worth reading existing papers again; the next backfill then does.
const FiguresVersion = 1

// figureJobTimeout bounds one paper, well inside staleClaimTimeout.
const figureJobTimeout = 6 * time.Minute

// queueFigures queues a paper whose PDF was just stored.
func queueFigures(docID, blobName string) {
	if !blob.Enabled() || docID == "" || blobName == "" {
		return
	}
	if err := db.EnqueueDocumentFigures(docID, blobName, FiguresVersion); err != nil {
		logging.Errorf("[figures] queue %s: %v", docID, err)
	}
}

// figureWorker reads queued papers' figures, one paper at a time.
func figureWorker() {
	claimID := workerID + "-figures"
	for {
		if !inflight.begin() {
			return // shutting down
		}
		if !runFigureClaim(claimID) {
			time.Sleep(4 * pollInterval)
		}
	}
}

// runFigureClaim claims and reads at most one paper, inside the in-flight
// span begun by the caller. It reports whether it found work.
func runFigureClaim(claimID string) bool {
	defer inflight.end()
	job, err := db.ClaimFigureJob(claimID)
	if err != nil {
		logging.Errorf("[figures] claim: %v", err)
		return false
	}
	if job == nil {
		return false
	}
	if err := processFigureJob(claimID, *job); err != nil {
		if errors.Is(err, db.ErrDocumentGone) {
			return true
		}
		logging.Errorf("[figures] %s: %v", job.DocumentID, err)
		if err := db.FailFigureJob(job.DocumentID, claimID, err.Error()); err != nil {
			logging.Errorf("[figures] record failure of %s: %v", job.DocumentID, err)
		}
	}
	return true
}

func processFigureJob(claimID string, job db.FigureJob) (err error) {
	defer func() {
		if r := recover(); r != nil {
			logging.LogPanic(context.Background(), "rag.processFigureJob", r)
			err = errors.New("internal error while reading the figures")
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), figureJobTimeout)
	defer cancel()

	f, err := staging.CreateTemp("figures-*.pdf")
	if err != nil {
		return fmt.Errorf("temp file: %w", err)
	}
	defer os.Remove(f.Name())
	err = blob.DownloadToFile(job.PDFBlob, f, blob.WorkerDownloadTimeout)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}

	var found []ExtractedFigure
	withParserGate(func() { found, err = ExtractFigures(ctx, f.Name()) })
	if err != nil {
		return err
	}
	// Images first: a row is only written for an image that is there.
	rows := make([]db.DocumentFigure, 0, len(found))
	for _, x := range found {
		if err := blob.UploadStream(blob.FigureBlobName(job.DocumentID, x.Key), bytes.NewReader(x.Image)); err != nil {
			return fmt.Errorf("store %s: %w", x.Key, err)
		}
		rows = append(rows, db.DocumentFigure{
			DocumentID: job.DocumentID, Key: x.Key, Kind: x.Kind, Label: x.Label, Caption: x.Caption, Page: x.Page,
			Body: x.Body, Mentions: x.Mentions, Width: x.Width, Height: x.Height, ContentType: x.ContentType,
		})
	}
	stale, err := db.FinishFigureJob(job.DocumentID, claimID, rows)
	if errors.Is(err, db.ErrDocumentGone) {
		// Its cleanup may already have run, so these are this job's to remove.
		if derr := blob.DeletePrefix(ctx, blob.FigurePrefix(job.DocumentID)); derr != nil {
			logging.Errorf("[figures] remove images of deleted %s: %v", job.DocumentID, derr)
		}
		return err
	}
	if err != nil {
		return err
	}
	for _, key := range stale {
		if err := blob.DeletePDF(blob.FigureBlobName(job.DocumentID, key)); err != nil {
			logging.Errorf("[figures] remove old %s of %s: %v", key, job.DocumentID, err)
		}
	}
	return nil
}

// CloneDocFigures gives a copied document the figures and tables of the one
// it was copied from, images included. The copy's row must exist. A document
// whose figures are still to be read gets queued on its own.
func CloneDocFigures(ctx context.Context, srcID, dstID, dstBlob string) error {
	if !blob.Enabled() {
		return nil
	}
	figs, err := db.ListDocumentFigures([]string{srcID})
	if err != nil {
		return err
	}
	for _, f := range figs {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := copyBlob(blob.FigureBlobName(srcID, f.Key), blob.FigureBlobName(dstID, f.Key)); err != nil {
			return fmt.Errorf("copy %s: %w", f.Key, err)
		}
	}
	if err := db.CopyDocumentFigures(srcID, dstID); err != nil {
		return err
	}
	queueFigures(dstID, dstBlob)
	return nil
}

func copyBlob(from, to string) error {
	rc, err := blob.OpenStreamTimeout(from, blob.WorkerDownloadTimeout)
	if err != nil {
		return err
	}
	defer rc.Close()
	return blob.UploadStream(to, rc)
}
