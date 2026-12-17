package db

import "time"

// ZoteroImportQueueItem represents a row in the zotero_import_queue table.
type ZoteroImportQueueItem struct {
	// StaleClaims counts the claims on it that went stale: the worker
	// holding it died or hung.
	StaleClaims int
	JobID       string
	BlobName    string
	FilePath    string
	ClaimedAt   *time.Time
	ClaimedBy   string
}

// EnqueueZoteroImport inserts a new entry into the Zotero import queue.
func EnqueueZoteroImport(jobID, blobName, filePath string) error {
	_, err := DB.Exec(`
		INSERT INTO zotero_import_queue (job_id, blob_name, file_path)
		VALUES ($1, $2, $3)
		ON CONFLICT (job_id) DO NOTHING
	`, jobID, blobName, filePath)
	return err
}

// ClaimZoteroImportBatch atomically claims up to batchSize unclaimed items
// using SELECT FOR UPDATE SKIP LOCKED so multiple worker replicas can pull
// without double-processing.
//
// Imports are taken in the order they were queued. An account has at most one
// running import of a kind (idx_jobs_one_running_per_user_type), so queue
// order takes the accounts in turn; ordering by the random job id, as before,
// let a later import overtake an earlier one indefinitely.
func ClaimZoteroImportBatch(batchSize int, claimedBy string) ([]ZoteroImportQueueItem, error) {
	rows, err := DB.Query(`
		UPDATE zotero_import_queue
		SET claimed_at = NOW(), claimed_by = $2
		WHERE job_id IN (
			SELECT job_id FROM zotero_import_queue
			WHERE claimed_at IS NULL AND NOT held
			ORDER BY enqueued_at, job_id
			LIMIT $1
			FOR UPDATE SKIP LOCKED
		)
		RETURNING job_id, blob_name, file_path, stale_claims
	`, batchSize, claimedBy)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []ZoteroImportQueueItem
	for rows.Next() {
		var item ZoteroImportQueueItem
		if err := rows.Scan(&item.JobID, &item.BlobName, &item.FilePath, &item.StaleClaims); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

// DeleteZoteroImportItem removes a completed or cancelled item from the queue.
func DeleteZoteroImportItem(jobID string) error {
	_, err := DB.Exec(`DELETE FROM zotero_import_queue WHERE job_id = $1`, jobID)
	return err
}

// MaxImportStaleClaims is how many stale claims an import (Zotero or
// reference list) survives: the worker that next claims it fails it instead.
const MaxImportStaleClaims = 2

// ReclaimStaleZoteroImport returns claims older than staleAfter to the
// unclaimed pool so another replica can pick them up if the original worker
// died mid-job.
func ReclaimStaleZoteroImport(staleAfter time.Duration) (int, error) {
	res, err := DB.Exec(`
		UPDATE zotero_import_queue
		SET claimed_at = NULL, claimed_by = '', stale_claims = stale_claims + 1
		WHERE claimed_at IS NOT NULL AND claimed_at < NOW() - $1::interval
	`, staleAfter.String())
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

// TouchZoteroImportClaim refreshes a claim the worker is still working on, so
// ReclaimStaleZoteroImport does not hand a long import to a second replica
// while the first is midway through it.
func TouchZoteroImportClaim(jobID string) error {
	_, err := DB.Exec(`UPDATE zotero_import_queue SET claimed_at = NOW() WHERE job_id = $1 AND claimed_at IS NOT NULL`, jobID)
	return err
}

// HoldZoteroImport parks a job that is waiting on its owner: its claim is
// released and it is not claimed again until UnholdZoteroImport.
func HoldZoteroImport(jobID string) error {
	_, err := DB.Exec(`UPDATE zotero_import_queue SET held = TRUE, claimed_at = NULL, claimed_by = '' WHERE job_id = $1`, jobID)
	return err
}

// UnholdZoteroImport returns a held job to the queue, after its owner has answered
// (or cancelled, so the worker can clean up after it).
func UnholdZoteroImport(jobID string) error {
	_, err := DB.Exec(`UPDATE zotero_import_queue SET held = FALSE WHERE job_id = $1`, jobID)
	return err
}

// ListExpiredHeldZoteroImports returns held imports whose job has waited on
// its owner longer than maxAge. Their staged uploads would otherwise sit in
// storage indefinitely.
func ListExpiredHeldZoteroImports(maxAge time.Duration) ([]string, error) {
	rows, err := DB.Query(`
		SELECT q.job_id FROM zotero_import_queue q
		JOIN jobs j ON j.id = q.job_id
		WHERE q.held AND j.updated_at < NOW() - $1::interval
	`, maxAge.String())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
