package db

import "time"

// PendingUpload records a PDF awaiting user confirmation of metadata.
// It replaces the in-memory pendingUploads map so multiple backend replicas
// can share upload state.
type PendingUpload struct {
	Token       string `json:"token"`
	UserID      string `json:"user_id"`
	FileName    string `json:"file_name"`
	ContentHash string `json:"content_hash"`
	// BlobName is set when blob storage is enabled; the PDF lives in blob.
	BlobName string `json:"blob_name"`
	// FilePath is set when blob storage is disabled; the PDF lives on local disk.
	FilePath string `json:"file_path"`
	// PageCount is computed once at extract-metadata time so confirmUpload does
	// not need to re-open the PDF — keeps the api off the 200 MB hot path.
	PageCount int `json:"page_count"`
	// SizeBytes is how much the staged PDF occupies. A staged upload already
	// costs its bytes, so it counts against the owner's storage limit until it
	// is either confirmed (and becomes a document) or purged as stale.
	SizeBytes int64     `json:"size_bytes"`
	CreatedAt time.Time `json:"created_at"`
}

// InsertPendingUpload stores a new pending upload record.
func InsertPendingUpload(p PendingUpload) error {
	_, err := DB.Exec(`
INSERT INTO pending_uploads (token, user_id, file_name, content_hash, blob_name, file_path, page_count, size_bytes, created_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
`, p.Token, p.UserID, p.FileName, p.ContentHash, p.BlobName, p.FilePath, p.PageCount, p.SizeBytes, p.CreatedAt)
	return err
}

// GetAndDeletePendingUpload atomically fetches and removes a pending upload by
// token and user ID. Returns (nil, nil) if the token does not exist or belongs
// to a different user.
func GetAndDeletePendingUpload(token, userID string) (*PendingUpload, error) {
	var p PendingUpload
	err := DB.QueryRow(`
DELETE FROM pending_uploads
WHERE token = $1 AND user_id = $2
RETURNING token, user_id, file_name, content_hash, blob_name, file_path, page_count, size_bytes, created_at
`, token, userID).Scan(
		&p.Token, &p.UserID, &p.FileName, &p.ContentHash, &p.BlobName, &p.FilePath, &p.PageCount, &p.SizeBytes, &p.CreatedAt,
	)
	if err != nil {
		if err.Error() == "sql: no rows in result set" {
			return nil, nil
		}
		return nil, err
	}
	return &p, nil
}

// PurgeStalePendingUploads deletes pending uploads older than maxAge.
// Returns the number of rows removed.
func PurgeStalePendingUploads(maxAge time.Duration) (int, error) {
	res, err := DB.Exec(
		`DELETE FROM pending_uploads WHERE created_at < NOW() - $1::interval`,
		maxAge.String(),
	)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}
