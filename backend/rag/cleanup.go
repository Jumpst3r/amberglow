package rag

import (
	"context"
	"fmt"
	"time"

	"github.com/Jumpst3r/amberglow/backend/blob"
	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
)

const (
	cleanupBatchSize    = 8
	cleanupPollInterval = 5 * time.Second

	payloadSyncBatchSize    = 16
	payloadSyncPollInterval = 5 * time.Second
)

// StartCleanupWorker launches a goroutine that drains document_cleanup_queue,
// removing Qdrant chunks and PDF blobs for documents the API tier has already
// deleted from Postgres. Keeping these slow operations off the request path
// lets user-facing DELETEs return as soon as the documents row is gone.
func StartCleanupWorker() {
	logging.GoForever("rag.cleanupWorker", func() { cleanupWorker() })
}

func cleanupWorker() {
	claimID := fmt.Sprintf("%s-cleanup", workerID)
	for {
		items, err := db.ClaimDocumentCleanupBatch(cleanupBatchSize, claimID)
		if err != nil {
			logging.Errorf("[cleanup] claim: %v", err)
			time.Sleep(cleanupPollInterval)
			continue
		}
		if len(items) == 0 {
			time.Sleep(cleanupPollInterval)
			continue
		}
		for _, it := range items {
			processCleanupItem(it)
		}
	}
}

// processCleanupItem reaps a single document's chunks and blob. On error the
// row is left claimed; ReclaimStaleDocumentCleanup will return it to the queue
// after staleClaimTimeout so another worker can retry.
func processCleanupItem(it db.DocumentCleanupItem) {
	if err := DeleteByDocID(it.DocID); err != nil {
		logging.Errorf("[cleanup] qdrant delete %s: %v", it.DocID, err)
		return
	}
	if err := blob.DeletePDF(it.BlobName); err != nil {
		logging.Errorf("[cleanup] blob delete %s (%s): %v", it.DocID, it.BlobName, err)
		return
	}
	// Derived files are caches, so a failure to remove them is logged rather
	// than holding the document in the queue.
	if err := blob.DeletePrefix(context.Background(), blob.PageRangePrefix(it.DocID)); err != nil {
		logging.Errorf("[cleanup] page-range cache delete %s: %v", it.DocID, err)
	}
	if err := blob.DeletePrefix(context.Background(), blob.FigurePrefix(it.DocID)); err != nil {
		logging.Errorf("[cleanup] figures delete %s: %v", it.DocID, err)
	}
	if err := blob.DeletePDF(blob.ThumbnailBlobName(it.DocID)); err != nil {
		logging.Errorf("[cleanup] thumbnail delete %s: %v", it.DocID, err)
	}
	if err := db.DeleteDocumentCleanupItem(it.DocID); err != nil {
		logging.Errorf("[cleanup] dequeue %s: %v", it.DocID, err)
	}
}

// StartPayloadSyncWorker launches a goroutine that drains
// document_payload_queue, applying Qdrant point-payload changes for documents
// whose Postgres row the API tier has already updated. Keeping the Qdrant write
// off the request path lets collection moves and metadata edits return as soon
// as Postgres is updated, even when Qdrant is cold-starting.
func StartPayloadSyncWorker() {
	logging.GoForever("rag.payloadSyncWorker", func() { payloadSyncWorker() })
}

func payloadSyncWorker() {
	claimID := fmt.Sprintf("%s-payload", workerID)
	for {
		items, err := db.ClaimPayloadUpdateBatch(payloadSyncBatchSize, claimID)
		if err != nil {
			logging.Errorf("[payload-sync] claim: %v", err)
			time.Sleep(payloadSyncPollInterval)
			continue
		}
		if len(items) == 0 {
			time.Sleep(payloadSyncPollInterval)
			continue
		}
		for _, it := range items {
			processPayloadUpdate(claimID, it)
		}
	}
}

// processPayloadUpdate applies a single payload change. On error the row is left
// claimed; ReclaimStalePayloadUpdates will return it to the queue after
// staleClaimTimeout so another worker can retry.
func processPayloadUpdate(claimID string, it db.DocumentPayloadUpdate) {
	if err := UpdatePayloadByDocID(it.DocID, it.Field, it.Value); err != nil {
		logging.Errorf("[payload-sync] qdrant set %s.%s: %v", it.DocID, it.Field, err)
		return
	}
	if err := db.DeletePayloadUpdateItem(claimID, it.DocID, it.Field); err != nil {
		logging.Errorf("[payload-sync] dequeue %s.%s: %v", it.DocID, it.Field, err)
	}
}
