package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// RefImportQueueItem is one staged file waiting for the refimport worker.
// Mirrors ZoteroImportQueueItem; pdfs_blob / pdfs_path optionally point at a
// companion archive of PDFs the user uploaded alongside the .bib/.ris file.
type RefImportQueueItem struct {
	// StaleClaims counts the claims on it that went stale: the worker
	// holding it died or hung.
	StaleClaims int
	JobID       string
	BlobName    string
	FilePath    string
	PDFsBlob    string
	PDFsPath    string
	ClaimedAt   *time.Time
	ClaimedBy   string
}

func EnqueueRefImport(jobID, blobName, filePath, pdfsBlob, pdfsPath string) error {
	_, err := DB.Exec(`
		INSERT INTO refimport_queue (job_id, blob_name, file_path, pdfs_blob, pdfs_path)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (job_id) DO NOTHING
	`, jobID, blobName, filePath, pdfsBlob, pdfsPath)
	return err
}

// ClaimRefImportBatch claims up to batchSize unclaimed, unheld reference-list
// imports, in the order they were queued (see ClaimZoteroImportBatch).
func ClaimRefImportBatch(batchSize int, claimedBy string) ([]RefImportQueueItem, error) {
	rows, err := DB.Query(`
		UPDATE refimport_queue
		SET claimed_at = NOW(), claimed_by = $2
		WHERE job_id IN (
			SELECT job_id FROM refimport_queue
			WHERE claimed_at IS NULL AND NOT held
			ORDER BY enqueued_at, job_id
			LIMIT $1
			FOR UPDATE SKIP LOCKED
		)
		RETURNING job_id, blob_name, file_path, pdfs_blob, pdfs_path, stale_claims
	`, batchSize, claimedBy)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []RefImportQueueItem
	for rows.Next() {
		var it RefImportQueueItem
		if err := rows.Scan(&it.JobID, &it.BlobName, &it.FilePath, &it.PDFsBlob, &it.PDFsPath, &it.StaleClaims); err != nil {
			return nil, err
		}
		items = append(items, it)
	}
	return items, rows.Err()
}

func DeleteRefImportItem(jobID string) error {
	_, err := DB.Exec(`DELETE FROM refimport_queue WHERE job_id = $1`, jobID)
	return err
}

// ReleaseRefImportClaim returns a claim to the unclaimed pool without deleting
// the queue row. Used when the worker pauses on awaiting_review so another
// (or the same) replica can pick the job back up after the user resolves
// duplicates and the api tier flags it ready.
func ReleaseRefImportClaim(jobID string) error {
	_, err := DB.Exec(`
		UPDATE refimport_queue
		SET claimed_at = NULL, claimed_by = ''
		WHERE job_id = $1
	`, jobID)
	return err
}

func ReclaimStaleRefImport(staleAfter time.Duration) (int, error) {
	res, err := DB.Exec(`
		UPDATE refimport_queue
		SET claimed_at = NULL, claimed_by = '', stale_claims = stale_claims + 1
		WHERE claimed_at IS NOT NULL AND claimed_at < NOW() - $1::interval
	`, staleAfter.String())
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

// ── Per-entry working set ─────────────────────────────────────────────────

// RefImportEntry is one parsed bibliographic record. Parsed and Matches are
// JSONB blobs; the refimport package owns the schema of those payloads —
// this layer treats them as opaque json.RawMessage so the db package does
// not need to import refimport (which would create a cycle: refimport →
// db → refimport).
type RefImportEntry struct {
	ID             string
	JobID          string
	EntryIndex     int
	Parsed         json.RawMessage
	Matches        json.RawMessage
	Resolution     sql.NullString
	ResolvedFields json.RawMessage
	DocumentID     sql.NullString
	Status         string
	ErrorMessage   string
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

func InsertRefImportEntry(jobID string, entryIndex int, parsed json.RawMessage) (string, error) {
	var id string
	err := DB.QueryRow(`
		INSERT INTO refimport_entries (job_id, entry_index, parsed)
		VALUES ($1, $2, $3)
		RETURNING id
	`, jobID, entryIndex, parsed).Scan(&id)
	return id, err
}

func SetRefImportEntryMatches(id string, matches json.RawMessage) error {
	_, err := DB.Exec(`
		UPDATE refimport_entries SET matches = $1, updated_at = NOW() WHERE id = $2
	`, matches, id)
	return err
}

func ListRefImportEntriesByJob(jobID string) ([]RefImportEntry, error) {
	rows, err := DB.Query(`
		SELECT id, job_id, entry_index, parsed, matches, resolution,
		       resolved_fields, document_id, status, error_message,
		       created_at, updated_at
		FROM refimport_entries
		WHERE job_id = $1
		ORDER BY entry_index
	`, jobID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RefImportEntry
	for rows.Next() {
		var e RefImportEntry
		var matches, resolved sql.NullString
		if err := rows.Scan(&e.ID, &e.JobID, &e.EntryIndex, &e.Parsed,
			&matches, &e.Resolution, &resolved, &e.DocumentID, &e.Status,
			&e.ErrorMessage, &e.CreatedAt, &e.UpdatedAt); err != nil {
			return nil, err
		}
		if matches.Valid {
			e.Matches = json.RawMessage(matches.String)
		}
		if resolved.Valid {
			e.ResolvedFields = json.RawMessage(resolved.String)
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func GetRefImportEntry(id string) (*RefImportEntry, error) {
	var e RefImportEntry
	var matches, resolved sql.NullString
	err := DB.QueryRow(`
		SELECT id, job_id, entry_index, parsed, matches, resolution,
		       resolved_fields, document_id, status, error_message,
		       created_at, updated_at
		FROM refimport_entries WHERE id = $1
	`, id).Scan(&e.ID, &e.JobID, &e.EntryIndex, &e.Parsed,
		&matches, &e.Resolution, &resolved, &e.DocumentID, &e.Status,
		&e.ErrorMessage, &e.CreatedAt, &e.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if matches.Valid {
		e.Matches = json.RawMessage(matches.String)
	}
	if resolved.Valid {
		e.ResolvedFields = json.RawMessage(resolved.String)
	}
	return &e, nil
}

// SetRefImportEntryResolution records the user's choice for one entry.
// resolvedFields may be nil (only used for "merge").
func SetRefImportEntryResolution(id, resolution string, resolvedFields json.RawMessage) error {
	_, err := DB.Exec(`
		UPDATE refimport_entries
		SET resolution = $1, resolved_fields = $2, updated_at = NOW()
		WHERE id = $3
	`, resolution, resolvedFields, id)
	return err
}

func MarkRefImportEntryDone(id, status, docID, errMsg string) error {
	var docIDArg any
	if docID != "" {
		docIDArg = docID
	}
	_, err := DB.Exec(`
		UPDATE refimport_entries
		SET status = $1, document_id = $2, error_message = $3, updated_at = NOW()
		WHERE id = $4
	`, status, docIDArg, errMsg, id)
	return err
}

// CountUnresolvedRefImportEntries returns the number of entries that still
// have a non-null `matches` value but no `resolution`. The worker uses this
// to decide whether to wait or proceed to the importing stage.
func CountUnresolvedRefImportEntries(jobID string) (int, error) {
	var n int
	err := DB.QueryRow(`
		SELECT COUNT(*) FROM refimport_entries
		WHERE job_id = $1 AND matches IS NOT NULL AND resolution IS NULL
	`, jobID).Scan(&n)
	return n, err
}

// HoldRefImport parks a job that is waiting on its owner: its claim is
// released and it is not claimed again until UnholdRefImport.
func HoldRefImport(jobID string) error {
	_, err := DB.Exec(`UPDATE refimport_queue SET held = TRUE, claimed_at = NULL, claimed_by = '' WHERE job_id = $1`, jobID)
	return err
}

// UnholdRefImport returns a held job to the queue, after its owner has answered
// (or cancelled, so the worker can clean up after it).
func UnholdRefImport(jobID string) error {
	_, err := DB.Exec(`UPDATE refimport_queue SET held = FALSE WHERE job_id = $1`, jobID)
	return err
}
