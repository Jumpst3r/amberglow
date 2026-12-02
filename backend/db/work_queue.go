package db

import (
	"database/sql"
	"fmt"
	"time"
)

// WorkQueueItem represents a row in the pdf_work_queue table.
type WorkQueueItem struct {
	JobID     string
	BlobName  string
	FilePath  string
	ClaimedAt *time.Time
	ClaimedBy string
}

// EnqueuePDFWork inserts a new entry into the PDF work queue.
func EnqueuePDFWork(jobID, blobName, filePath string) error {
	_, err := DB.Exec(`
INSERT INTO pdf_work_queue (job_id, blob_name, file_path)
VALUES ($1, $2, $3)
ON CONFLICT (job_id) DO NOTHING
`, jobID, blobName, filePath)
	return err
}

// ClaimPDFWorkBatch claims up to batchSize unclaimed items for the given claimedBy
// identifier using SELECT FOR UPDATE SKIP LOCKED, oldest first, so a PDF is not
// passed over indefinitely by ones queued after it. Returns the claimed items.
func ClaimPDFWorkBatch(batchSize int, claimedBy string) ([]WorkQueueItem, error) {
	rows, err := DB.Query(`
UPDATE pdf_work_queue
SET claimed_at = NOW(), claimed_by = $2
WHERE job_id IN (
SELECT job_id FROM pdf_work_queue
WHERE claimed_at IS NULL
ORDER BY enqueued_at, job_id
LIMIT $1
FOR UPDATE SKIP LOCKED
)
RETURNING job_id, blob_name, file_path
`, batchSize, claimedBy)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []WorkQueueItem
	for rows.Next() {
		var item WorkQueueItem
		if err := rows.Scan(&item.JobID, &item.BlobName, &item.FilePath); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

// DeletePDFWorkItem removes a completed or cancelled item from the queue.
func DeletePDFWorkItem(jobID string) error {
	_, err := DB.Exec(`DELETE FROM pdf_work_queue WHERE job_id = $1`, jobID)
	return err
}

// ReleasePDFWorkClaims returns every row claimed by a claimant whose ID
// starts with prefix to the queue. A worker replica calls it on its way down,
// with its own process prefix, for the jobs it could not finish.
func ReleasePDFWorkClaims(prefix string) (int, error) {
	res, err := DB.Exec(`
UPDATE pdf_work_queue
SET claimed_at = NULL, claimed_by = ''
WHERE claimed_at IS NOT NULL AND left(claimed_by, length($1)) = $1
`, prefix)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

// ReclaimStalePDFWork re-makes stale claimed items (where the claiming replica
// may have died) available for re-claim. Items claimed more than staleAfter ago
// are unclaimed.
func ReclaimStalePDFWork(staleAfter time.Duration) (int, error) {
	res, err := DB.Exec(`
UPDATE pdf_work_queue
SET claimed_at = NULL, claimed_by = ''
WHERE claimed_at IS NOT NULL AND claimed_at < NOW() - $1::interval
`, staleAfter.String())
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

// RequeueOrphanedPDFJobs gives a work-queue row back to every PDF job that is
// still "running" but has no row, and has not moved for staleAfter. That is a
// job whose enqueue never landed, the one failure ReclaimStalePDFWork cannot
// see because there is no claim to reclaim.
//
// It replaces the worker's old startup resume, which re-queued every running
// job it found. The API tier creates jobs as "running" the moment they are
// queued, so a worker cold-starting into a backlog took fresh jobs for
// interrupted ones — and re-ran any that finished before the resume reached
// them, failing the second run on documents_pkey. A job being worked on always
// has its row (processOne deletes it only after the job is terminal), and a
// queued one always has its row, so neither matches here; the age check keeps
// the gap between creating a job and enqueueing it out of reach.
//
// Being one statement, it is safe to run from every replica at once.
func RequeueOrphanedPDFJobs(staleAfter time.Duration) ([]string, error) {
	rows, err := DB.Query(`
INSERT INTO pdf_work_queue (job_id, blob_name, file_path)
SELECT j.id, COALESCE(j.extra->>'blob_name', ''), COALESCE(j.extra->>'file_path', '')
FROM jobs j
WHERE j.type = 'pdf'
  AND j.status = 'running'
  AND j.updated_at < NOW() - $1::interval
  AND NOT EXISTS (SELECT 1 FROM pdf_work_queue q WHERE q.job_id = j.id)
ON CONFLICT (job_id) DO NOTHING
RETURNING job_id
`, staleAfter.String())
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

// GetJobByID returns the full jobs row for the given job ID. Used to
// load job state from DB when the job is not in the local in-memory registry
// (e.g. cross-replica in ACA). Returns nil, nil when not found.
func GetJobByID(jobID string) (*JobRow, error) {
	row := DB.QueryRow(
		`SELECT id, user_id, type, status, progress_current, progress_total, message, error_message, extra, started_at, updated_at FROM jobs WHERE id = $1`,
		jobID,
	)
	r, err := scanJobRow(row)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, fmt.Errorf("load job %s: %w", jobID, err)
	}
	return r, nil
}
