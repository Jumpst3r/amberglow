package db

import (
	"time"

	"github.com/lib/pq"
)

// FailedJob is one failed or abandoned background job as the console lists
// it. It deliberately carries no file name: what a user uploaded is not the
// console's to show.
type FailedJob struct {
	ID        string    `json:"id"`
	UserID    string    `json:"user_id"`
	Type      string    `json:"type"`
	Status    string    `json:"status"`
	Error     string    `json:"error"`
	UpdatedAt time.Time `json:"updated_at"`
}

// IngestHealth is the console's ingest page: the PDF queue, why jobs fail,
// and the failed jobs nobody has dismissed yet.
type IngestHealth struct {
	Days            int         `json:"days"`
	PDFQueueDepth   int         `json:"pdf_queue_depth"`
	OldestPDFQueued *time.Time  `json:"oldest_pdf_queued"`
	PDFFailures     []CountRow  `json:"pdf_failures"`
	JobFailures     []CountRow  `json:"job_failures"`
	Failed          []FailedJob `json:"failed"`
	FailedTotal     int         `json:"failed_total"`
	Dismissed       int         `json:"dismissed"`
}

// failedJobsWindow selects failed or abandoned jobs updated in the last $1 days.
const failedJobsWindow = `status IN ('failed', 'abandoned') AND updated_at >= NOW() - make_interval(days => $1)`

// GetIngestHealth computes the ingest page over the last days days, listing at
// most limit undismissed failures, newest first.
func GetIngestHealth(days, limit int) (*IngestHealth, error) {
	if days <= 0 || days > 365 {
		days = 30
	}
	h := &IngestHealth{Days: days, PDFFailures: []CountRow{}, JobFailures: []CountRow{}, Failed: []FailedJob{}}

	if err := DB.QueryRow(`SELECT COUNT(*), MIN(enqueued_at) FROM pdf_work_queue`).Scan(&h.PDFQueueDepth, &h.OldestPDFQueued); err != nil {
		return nil, err
	}
	// Failure reasons, normalised to their first line and trimmed, so the same
	// error with a different file name groups together often enough to read.
	if err := ScanCounts(&h.PDFFailures, `
		SELECT LEFT(split_part(COALESCE(NULLIF(error_detail, ''), NULLIF(error_message, ''), 'unknown error'), E'\n', 1), 120), COUNT(*)
		FROM jobs WHERE type = 'pdf' AND status = 'failed' AND updated_at >= NOW() - make_interval(days => $1)
		GROUP BY 1 ORDER BY 2 DESC LIMIT 20`, days); err != nil {
		return nil, err
	}
	if err := ScanCounts(&h.JobFailures, `
		SELECT type, COUNT(*) FROM jobs WHERE `+failedJobsWindow+`
		GROUP BY type ORDER BY 2 DESC`, days); err != nil {
		return nil, err
	}
	if err := DB.QueryRow(`
		SELECT COUNT(*) FILTER (WHERE dismissed_at IS NULL), COUNT(*) FILTER (WHERE dismissed_at IS NOT NULL)
		FROM jobs WHERE `+failedJobsWindow, days).Scan(&h.FailedTotal, &h.Dismissed); err != nil {
		return nil, err
	}

	rows, err := DB.Query(`
		SELECT id::text, user_id, type, status,
			LEFT(split_part(COALESCE(NULLIF(error_detail, ''), NULLIF(error_message, ''), NULLIF(message, ''), ''), E'\n', 1), 300),
			updated_at
		FROM jobs WHERE `+failedJobsWindow+` AND dismissed_at IS NULL
		ORDER BY updated_at DESC LIMIT $2`, days, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var j FailedJob
		if err := rows.Scan(&j.ID, &j.UserID, &j.Type, &j.Status, &j.Error, &j.UpdatedAt); err != nil {
			return nil, err
		}
		h.Failed = append(h.Failed, j)
	}
	return h, rows.Err()
}

// DismissFailedJobs marks failed or abandoned jobs as looked at, so they leave
// the console's list and attention badge. It returns how many it marked.
func DismissFailedJobs(ids []string) (int, error) {
	res, err := DB.Exec(`UPDATE jobs SET dismissed_at = NOW()
		WHERE id::text = ANY($1) AND status IN ('failed', 'abandoned') AND dismissed_at IS NULL`, pq.Array(ids))
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}
