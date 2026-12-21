package db

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/lib/pq"
)

// JobRow represents a row in the jobs table.
type JobRow struct {
	ID              string         `json:"id"`
	UserID          string         `json:"user_id"`
	Type            string         `json:"type"`
	Status          string         `json:"status"`
	ProgressCurrent int            `json:"progress_current"`
	ProgressTotal   int            `json:"progress_total"`
	Message         string         `json:"message"`
	ErrorMessage    string         `json:"error_message"`
	Extra           map[string]any `json:"extra"`
	StartedAt       time.Time      `json:"started_at"`
	UpdatedAt       time.Time      `json:"updated_at"`
}

// InsertJob creates a new job row and returns the generated ID.
func InsertJob(row JobRow) (string, error) {
	extraJSON, err := json.Marshal(row.Extra)
	if err != nil {
		extraJSON = []byte("{}")
	}
	var id string
	err = DB.QueryRow(`
		INSERT INTO jobs (id, user_id, type, status, progress_current, progress_total, message, error_message, extra, started_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
		RETURNING id`,
		row.ID, row.UserID, row.Type, row.Status, row.ProgressCurrent, row.ProgressTotal,
		row.Message, row.ErrorMessage, extraJSON, row.StartedAt, row.UpdatedAt,
	).Scan(&id)
	return id, err
}

// UpdateJobProgress updates the progress fields for a job.
func UpdateJobProgress(id string, current, total int, message string) error {
	_, err := DB.Exec(`
		UPDATE jobs SET progress_current = $2, progress_total = $3, message = $4, updated_at = NOW()
		WHERE id = $1`,
		id, current, total, message,
	)
	return err
}

// UpdateJobStatus updates the status and optionally the error message.
func UpdateJobStatus(id, status, errMsg string) error {
	_, err := DB.Exec(`
		UPDATE jobs SET status = $2, error_message = $3, updated_at = NOW()
		WHERE id = $1`,
		id, status, errMsg,
	)
	return err
}

// UpdateJobFailure records a failed job: errMsg is the message its owner is
// shown, detail the full error behind it, kept for the admin console only.
func UpdateJobFailure(id, status, errMsg, detail string) error {
	_, err := DB.Exec(`
		UPDATE jobs SET status = $2, error_message = $3, error_detail = $4, updated_at = NOW()
		WHERE id = $1`,
		id, status, errMsg, detail,
	)
	return err
}

// UpdateJobExtra updates the extra JSONB field for a job.
func UpdateJobExtra(id string, extra map[string]any) error {
	extraJSON, err := json.Marshal(extra)
	if err != nil {
		return err
	}
	_, err = DB.Exec(`UPDATE jobs SET extra = $2, updated_at = NOW() WHERE id = $1`, id, extraJSON)
	return err
}

// GetLatestJobByUserAndType returns the most recent job of the given type for the user.
func GetLatestJobByUserAndType(userID, jobType string) (*JobRow, error) {
	row := DB.QueryRow(`
		SELECT id, user_id, type, status, progress_current, progress_total, message, error_message, extra, started_at, updated_at
		FROM jobs WHERE user_id = $1 AND type = $2
		ORDER BY started_at DESC LIMIT 1`,
		userID, jobType,
	)
	return scanJobRow(row)
}

// ListJobsByUserAndType returns all jobs of the given type for the user, ordered by started_at DESC.
func ListJobsByUserAndType(userID, jobType string, limit int) ([]JobRow, error) {
	rows, err := DB.Query(`
		SELECT id, user_id, type, status, progress_current, progress_total, message, error_message, extra, started_at, updated_at
		FROM jobs WHERE user_id = $1 AND type = $2
		ORDER BY started_at DESC LIMIT $3`,
		userID, jobType, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanJobRows(rows)
}

// ListJobsByUserAndTypes returns all jobs of any of the given types for the
// user, ordered by started_at DESC.
func ListJobsByUserAndTypes(userID string, jobTypes []string, limit int) ([]JobRow, error) {
	if len(jobTypes) == 0 {
		return nil, nil
	}
	rows, err := DB.Query(`
		SELECT id, user_id, type, status, progress_current, progress_total, message, error_message, extra, started_at, updated_at
		FROM jobs WHERE user_id = $1 AND type = ANY($2)
		ORDER BY started_at DESC LIMIT $3`,
		userID, pq.Array(jobTypes), limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanJobRows(rows)
}

// ListJobsByType returns all jobs of the given type, ordered by started_at DESC.
func ListJobsByType(jobType string, limit int) ([]JobRow, error) {
	rows, err := DB.Query(`
		SELECT id, user_id, type, status, progress_current, progress_total, message, error_message, extra, started_at, updated_at
		FROM jobs WHERE type = $1
		ORDER BY started_at DESC LIMIT $2`,
		jobType, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanJobRows(rows)
}

// HasRunningJob checks if a running job exists for the given user and type.
func HasRunningJob(userID, jobType string) (bool, error) {
	var exists bool
	err := DB.QueryRow(`SELECT EXISTS(SELECT 1 FROM jobs WHERE user_id = $1 AND type = $2 AND status = 'running')`,
		userID, jobType,
	).Scan(&exists)
	return exists, err
}

type scannable interface {
	Scan(dest ...any) error
}

func scanJobRow(s scannable) (*JobRow, error) {
	var r JobRow
	var extraJSON []byte
	err := s.Scan(&r.ID, &r.UserID, &r.Type, &r.Status, &r.ProgressCurrent, &r.ProgressTotal,
		&r.Message, &r.ErrorMessage, &extraJSON, &r.StartedAt, &r.UpdatedAt)
	if err != nil {
		return nil, err
	}
	if len(extraJSON) > 0 {
		_ = json.Unmarshal(extraJSON, &r.Extra)
	}
	if r.Extra == nil {
		r.Extra = map[string]any{}
	}
	return &r, nil
}

// StagedFile is an upload staged for a job or a confirmation: a blob in the
// blob store, a file on local disk, or neither (both empty).
type StagedFile struct {
	BlobName string
	FilePath string
}

// PurgeFailedJobs deletes jobs with status='failed' whose updated_at is older
// than the given age, and returns how many went and the staged uploads they
// leave behind, for the caller to delete.
//
// Those are what the jobs named (a PDF job's blob_name and file_path) and what
// their import queue rows named, which go with the job by cascade. Nothing
// else deletes them once the job row is gone, and a failed job's storage stops
// counting against its owner, so without this they would pile up outside
// every quota. A staged upload is kept while anything still uses it: a
// document (trashed included) whose PDF it became, or another job, such as
// the retry of a failed one, which reuses its upload.
func PurgeFailedJobs(age time.Duration) (int, []StagedFile, error) {
	tx, err := DB.Begin()
	if err != nil {
		return 0, nil, err
	}
	defer tx.Rollback() //nolint:errcheck
	var ids []string
	rows, err := tx.Query(`
		SELECT id FROM jobs
		WHERE status = 'failed' AND updated_at < NOW() - $1::interval
		FOR UPDATE SKIP LOCKED`,
		fmt.Sprintf("%d seconds", int(age.Seconds())),
	)
	if err != nil {
		return 0, nil, err
	}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, nil, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, nil, err
	}
	if len(ids) == 0 {
		return 0, nil, nil
	}

	var staged []StagedFile
	rows, err = tx.Query(`
		WITH gone AS (SELECT unnest($1::uuid[]) AS id),
		cand AS (
			SELECT COALESCE(extra->>'blob_name', '') AS blob, COALESCE(extra->>'file_path', '') AS path
			FROM jobs WHERE id IN (SELECT id FROM gone)
			UNION
			SELECT blob_name, file_path FROM zotero_import_queue WHERE job_id IN (SELECT id FROM gone)
			UNION
			SELECT blob_name, file_path FROM refimport_queue WHERE job_id IN (SELECT id FROM gone)
			UNION
			SELECT pdfs_blob, pdfs_path FROM refimport_queue WHERE job_id IN (SELECT id FROM gone)
		)
		SELECT
			CASE WHEN cand.blob <> ''
			      AND NOT EXISTS (SELECT 1 FROM documents d WHERE d.pdf_blob_name = cand.blob)
			      AND NOT EXISTS (SELECT 1 FROM jobs j WHERE j.id NOT IN (SELECT id FROM gone)
			                      AND j.extra->>'blob_name' = cand.blob)
			     THEN cand.blob ELSE '' END,
			CASE WHEN cand.path <> ''
			      AND NOT EXISTS (SELECT 1 FROM jobs j WHERE j.id NOT IN (SELECT id FROM gone)
			                      AND j.extra->>'file_path' = cand.path)
			     THEN cand.path ELSE '' END
		FROM cand`, pq.Array(ids))
	if err != nil {
		return 0, nil, err
	}
	for rows.Next() {
		var f StagedFile
		if err := rows.Scan(&f.BlobName, &f.FilePath); err != nil {
			rows.Close()
			return 0, nil, err
		}
		if f.BlobName != "" || f.FilePath != "" {
			staged = append(staged, f)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, nil, err
	}

	res, err := tx.Exec(`DELETE FROM jobs WHERE id = ANY($1::uuid[])`, pq.Array(ids))
	if err != nil {
		return 0, nil, err
	}
	if err := tx.Commit(); err != nil {
		return 0, nil, err
	}
	n, _ := res.RowsAffected()
	return int(n), staged, nil
}

// FailStalledJobs marks jobs that have not reported progress within the given
// window as failed, with an error the UI can show.
//
// Otherwise a job no worker ever picks up (the API is running but the
// ingestion worker is not) would sit at "queued" forever with no error.
//
// Jobs waiting on the user — the .bib/.ris importer parked at awaiting_review,
// or anything explicitly paused — are left alone however long they sit, and so
// is a PDF waiting in the work queue while other PDF jobs are still finishing.
//
// Called periodically from the API rather than the worker, so it still runs
// when no worker is up.
func FailStalledJobs(stallAfter time.Duration) ([]StalledJob, error) {
	rows, err := DB.Query(`
		UPDATE jobs
		SET status = 'failed',
		    error_message = 'This job stopped reporting progress and was timed out. ' ||
		                    'If you are self-hosting, check that the ingestion worker is running.',
		    updated_at = NOW()
		WHERE status IN ('running', 'queued')
		  AND updated_at < NOW() - $1::interval
		  -- A job waiting on the user is not stalled. The .bib/.ris importer
		  -- parks at awaiting_review with status 'running' until the person
		  -- resolves its duplicate matches, which can take as long as they
		  -- like; 'paused' is the same situation by a different name.
		  AND COALESCE(extra->>'stage', '') <> 'awaiting_review'
		  -- A PDF still waiting its turn in the work queue is not stalled
		  -- while the queue is moving. A large Zotero import queues hundreds
		  -- of PDFs at once, and the last of them can wait well past the
		  -- window behind the ones ahead. It is stalled only when no PDF job
		  -- has made progress for the whole window, as when no worker is up.
		  AND NOT (
		    EXISTS (SELECT 1 FROM pdf_work_queue q
		            WHERE q.job_id = jobs.id AND q.claimed_at IS NULL)
		    AND EXISTS (SELECT 1 FROM jobs p
		                WHERE p.type = 'pdf' AND p.id <> jobs.id
		                  AND p.status IN ('running', 'done', 'completed')
		                  AND p.updated_at >= NOW() - $1::interval)
		  )
		RETURNING id, type, user_id, COALESCE(extra->>'stage', ''), message, started_at`,
		fmt.Sprintf("%d seconds", int(stallAfter.Seconds())),
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []StalledJob
	for rows.Next() {
		var j StalledJob
		if err := rows.Scan(&j.ID, &j.Type, &j.UserID, &j.Stage, &j.LastMessage, &j.StartedAt); err != nil {
			return out, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

// StalledJob is one job FailStalledJobs timed out, with what it was last
// doing, so the sweep can log which job died where rather than only how many.
type StalledJob struct {
	ID          string
	Type        string
	UserID      string
	Stage       string
	LastMessage string
	StartedAt   time.Time
}

// MarkStaleZoteroJobsAsAbandoned marks any zotero-import jobs for a user that have
// been running for >15 minutes without updates as abandoned, so they don't block
// new imports due to the unique constraint idx_jobs_one_running_per_user_type.
// It returns the ids it changed, so the caller can tell open streams.
func MarkStaleZoteroJobsAsAbandoned(userID string) ([]string, error) {
	rows, err := DB.Query(`
		UPDATE jobs
		SET status = 'abandoned', updated_at = NOW()
		WHERE user_id = $1
		  AND type = 'zotero-import'
		  AND status = 'running'
		  AND updated_at < NOW() - INTERVAL '15 minutes'
		RETURNING id`,
		userID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return ids, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

type rowsScanner interface {
	Next() bool
	Scan(dest ...any) error
	Err() error
}

func scanJobRows(rows rowsScanner) ([]JobRow, error) {
	var result []JobRow
	for rows.Next() {
		var r JobRow
		var extraJSON []byte
		if err := rows.Scan(&r.ID, &r.UserID, &r.Type, &r.Status, &r.ProgressCurrent, &r.ProgressTotal,
			&r.Message, &r.ErrorMessage, &extraJSON, &r.StartedAt, &r.UpdatedAt); err != nil {
			return nil, err
		}
		if len(extraJSON) > 0 {
			_ = json.Unmarshal(extraJSON, &r.Extra)
		}
		if r.Extra == nil {
			r.Extra = map[string]any{}
		}
		result = append(result, r)
	}
	return result, rows.Err()
}
