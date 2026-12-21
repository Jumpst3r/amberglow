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

// EnqueuePDFWork inserts a new entry into the PDF work queue, under the
// account that owns the job (the claim shares the pipelines between accounts).
func EnqueuePDFWork(jobID, blobName, filePath string) error {
	_, err := DB.Exec(`
INSERT INTO pdf_work_queue (job_id, blob_name, file_path, user_id)
VALUES ($1, $2, $3, COALESCE((SELECT user_id FROM jobs WHERE id = $1), ''))
ON CONFLICT (job_id) DO NOTHING
`, jobID, blobName, filePath)
	return err
}

// ClaimPDFWorkBatch claims up to batchSize unclaimed items for the given
// claimedBy identifier using SELECT FOR UPDATE SKIP LOCKED, and returns them.
//
// The pipelines are shared round-robin between accounts: the next PDF is the
// oldest queued one of the account with the fewest PDFs in progress, ties
// going to the account whose oldest PDF has waited longest. One account's
// thousand-paper import therefore takes every pipeline only while nobody else
// is waiting, and a paper uploaded during it waits for one pipeline to come
// free rather than for the import to finish. Within an account PDFs go oldest
// first, so none is passed over indefinitely by ones queued after it.
//
// The accounts with queued work are found by a skip scan over
// idx_pdf_work_queue_queued_by_user (one index probe per account, however
// long each account's queue), and the claimed rows counted per account through
// idx_pdf_work_queue_claimed_by_user, which holds only the rows in progress.
// Each account offers its first few PDFs, so a candidate another replica has
// just locked is skipped rather than leaving this one empty-handed. Replicas
// claiming at the same instant see the same counts, so the shares are fair
// over time rather than at every instant.
func ClaimPDFWorkBatch(batchSize int, claimedBy string) ([]WorkQueueItem, error) {
	rows, err := DB.Query(`
WITH RECURSIVE owners AS (
	(SELECT user_id FROM pdf_work_queue WHERE claimed_at IS NULL ORDER BY user_id LIMIT 1)
	UNION ALL
	SELECT (SELECT q.user_id FROM pdf_work_queue q
		WHERE q.claimed_at IS NULL AND q.user_id > o.user_id
		ORDER BY q.user_id LIMIT 1)
	FROM owners o
	WHERE o.user_id IS NOT NULL
),
candidates AS (
	SELECT h.job_id, h.enqueued_at,
		h.turn + (SELECT count(*) FROM pdf_work_queue c
			WHERE c.claimed_at IS NOT NULL AND c.user_id = o.user_id) AS share
	FROM owners o
	CROSS JOIN LATERAL (
		SELECT q.job_id, q.enqueued_at,
			row_number() OVER (ORDER BY q.enqueued_at, q.job_id) AS turn
		FROM pdf_work_queue q
		WHERE q.claimed_at IS NULL AND q.user_id = o.user_id
		ORDER BY q.enqueued_at, q.job_id
		LIMIT $1 + 4
	) h
	WHERE o.user_id IS NOT NULL
),
picked AS (
	SELECT q.job_id
	FROM pdf_work_queue q
	JOIN candidates c ON c.job_id = q.job_id
	WHERE q.claimed_at IS NULL
	ORDER BY c.share, c.enqueued_at, c.job_id
	LIMIT $1
	FOR UPDATE OF q SKIP LOCKED
)
UPDATE pdf_work_queue
SET claimed_at = NOW(), claimed_by = $2
WHERE job_id IN (SELECT job_id FROM picked)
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
// The worker must not simply re-queue every "running" job at startup: the API
// creates jobs as "running" the moment they are queued, so that would re-run
// fresh jobs and fail the second run on documents_pkey. A job being worked on
// or still queued always has its row (processOne deletes it only after the
// job is terminal), so neither matches here; the age check keeps the gap
// between creating a job and enqueueing it out of reach.
//
// Being one statement, it is safe to run from every replica at once.
func RequeueOrphanedPDFJobs(staleAfter time.Duration) ([]string, error) {
	rows, err := DB.Query(`
INSERT INTO pdf_work_queue (job_id, blob_name, file_path, user_id)
SELECT j.id, COALESCE(j.extra->>'blob_name', ''), COALESCE(j.extra->>'file_path', ''), j.user_id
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

// GetJobByID returns the full jobs row for the given job ID. Used to load job
// state when the job is not in this replica's in-memory registry. Returns
// nil, nil when not found.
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
