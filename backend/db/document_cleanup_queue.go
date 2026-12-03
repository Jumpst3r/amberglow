package db

import "time"

// DocumentCleanupItem is a row from document_cleanup_queue describing a
// document whose Postgres row has already been removed and whose Qdrant chunks
// and PDF blob still need to be reaped.
type DocumentCleanupItem struct {
	DocID    string
	BlobName string
}

// EnqueueDocumentCleanup records that the given document needs its Qdrant
// chunks and PDF blob removed asynchronously. Safe to call multiple times for
// the same docID — duplicates are coalesced and the row is reset to unclaimed
// so a stuck cleanup can be retried by re-enqueuing.
func EnqueueDocumentCleanup(docID, blobName string) error {
	_, err := DB.Exec(`
		INSERT INTO document_cleanup_queue (doc_id, blob_name)
		VALUES ($1, $2)
		ON CONFLICT (doc_id) DO UPDATE SET
			blob_name  = EXCLUDED.blob_name,
			claimed_at = NULL,
			claimed_by = ''
	`, docID, blobName)
	return err
}

// ClaimDocumentCleanupBatch claims up to batchSize unclaimed cleanup items for
// the given claimedBy identifier using SELECT FOR UPDATE SKIP LOCKED so
// multiple worker replicas can drain the queue without double-processing.
func ClaimDocumentCleanupBatch(batchSize int, claimedBy string) ([]DocumentCleanupItem, error) {
	rows, err := DB.Query(`
		UPDATE document_cleanup_queue
		SET claimed_at = NOW(), claimed_by = $2
		WHERE doc_id IN (
			SELECT doc_id FROM document_cleanup_queue
			WHERE claimed_at IS NULL
			ORDER BY enqueued_at
			LIMIT $1
			FOR UPDATE SKIP LOCKED
		)
		RETURNING doc_id, blob_name
	`, batchSize, claimedBy)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []DocumentCleanupItem
	for rows.Next() {
		var it DocumentCleanupItem
		if err := rows.Scan(&it.DocID, &it.BlobName); err != nil {
			return nil, err
		}
		items = append(items, it)
	}
	return items, rows.Err()
}

// DeleteDocumentCleanupItem removes a successfully reaped item from the queue.
func DeleteDocumentCleanupItem(docID string) error {
	_, err := DB.Exec(`DELETE FROM document_cleanup_queue WHERE doc_id = $1`, docID)
	return err
}

// ReclaimStaleDocumentCleanup re-makes claimed items available when the
// claiming replica appears to have died (claim older than staleAfter).
func ReclaimStaleDocumentCleanup(staleAfter time.Duration) (int, error) {
	res, err := DB.Exec(`
		UPDATE document_cleanup_queue
		SET claimed_at = NULL, claimed_by = ''
		WHERE claimed_at IS NOT NULL AND claimed_at < NOW() - $1::interval
	`, staleAfter.String())
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}
