package rag

import (
	"context"
	"github.com/Jumpst3r/amberglow/backend/staging"
	"io"
	"os"
	"sync"
	"time"

	"github.com/Jumpst3r/amberglow/backend/blob"
	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/parserexec"
)

// sizeBackfillBatch is how many documents one sweep measures. Small on
// purpose: this is a HEAD request per document against blob storage, run
// beside real ingestion work, and there is no deadline on finishing.
const sizeBackfillBatch = 50

// backfillDocumentSizes fills in file_size_bytes for documents ingested before
// the column existed.
//
// Without it every library that predates storage accounting reports a
// footprint of zero, which would make the meter a lie and the limit
// unenforceable against exactly the libraries most likely to be near it. The
// size is read from blob storage's metadata, so nothing is downloaded.
//
// Only meaningful where blob storage is configured: in the local-disk dev
// fallback the ingested file is long gone by the time this runs, and those
// rows keep their zero.
//
// Returns how many rows it measured.
func backfillDocumentSizes() int {
	if !blob.Enabled() {
		return 0
	}
	targets, err := db.DocumentsMissingFileSize(sizeBackfillBatch)
	if err != nil {
		logging.Errorf("[maintenance] storage backfill: list documents: %v", err)
		return 0
	}

	measured := 0
	for _, t := range targets {
		size, err := blob.Size(t.BlobName)
		if err != nil {
			// A missing blob is not worth retrying forever, but it is also not
			// worth a write: the row keeps its zero and the cleanup queue owns
			// the question of whether the document should still exist.
			logging.Errorf("[maintenance] storage backfill: size of %s: %v", t.BlobName, err)
			continue
		}
		if size <= 0 {
			continue
		}
		if err := db.SetDocumentFileSize(t.DocID, size); err != nil {
			logging.Errorf("[maintenance] storage backfill: record size for doc %s: %v", t.DocID, err)
			continue
		}
		measured++
	}
	return measured
}

// pageBackfillBatch is how many PDFs one sweep downloads to count pages.
// Each is a full blob download, so the batch is smaller than the size sweep.
const pageBackfillBatch = 10

var (
	pageBackfillMu sync.Mutex
	// pageBackfillFailed remembers documents whose page count could not be
	// read (a missing blob, a PDF pdfinfo rejects), so one bad file does not
	// pin every sweep. Per process: a restart retries them once.
	pageBackfillFailed []string
)

// backfillPageCounts fills in page_count for documents ingested before pages
// were counted. A zero count shows as "Pages: 0" to agents and breaks the
// library's % read.
//
// Returns how many rows it counted.
func backfillPageCounts() int {
	if !blob.Enabled() {
		return 0
	}
	pageBackfillMu.Lock()
	defer pageBackfillMu.Unlock()

	targets, err := db.DocumentsMissingPageCount(pageBackfillBatch, pageBackfillFailed)
	if err != nil {
		logging.Errorf("[maintenance] page-count backfill: list documents: %v", err)
		return 0
	}
	counted := 0
	for _, t := range targets {
		n, err := countBlobPages(t.BlobName)
		if err != nil || n <= 0 {
			logging.Warnf("[maintenance] page-count backfill: %s: pages=%d err=%v", t.BlobName, n, err)
			pageBackfillFailed = append(pageBackfillFailed, t.DocID)
			continue
		}
		if err := db.SetDocumentPageCount(t.DocID, n); err != nil {
			logging.Errorf("[maintenance] page-count backfill: record pages for doc %s: %v", t.DocID, err)
			pageBackfillFailed = append(pageBackfillFailed, t.DocID)
			continue
		}
		counted++
	}
	return counted
}

func countBlobPages(blobName string) (int, error) {
	r, err := blob.OpenStream(blobName)
	if err != nil {
		return 0, err
	}
	defer r.Close()
	f, err := staging.CreateTemp("pagecount-*.pdf")
	if err != nil {
		return 0, err
	}
	defer os.Remove(f.Name())
	if _, err := io.Copy(f, r); err != nil {
		f.Close()
		return 0, err
	}
	f.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	return parserexec.PDFPageCount(ctx, f.Name()), nil
}
