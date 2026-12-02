package db

import (
	"database/sql"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"os"
	"strconv"
	"strings"
	"time"
)

// TrashedDocument is a row in the trash, with the one thing the live library
// list does not carry: when it was deleted, and therefore how long is left.
type TrashedDocument struct {
	Document
	DeletedAt time.Time `json:"deleted_at"`
	DeletedBy string    `json:"deleted_by"`
}

// SoftDeleteDocument moves a document to the trash. The row, its chunks and its
// blob all survive — nothing is enqueued for cleanup, because there would be
// nothing to restore if it were.
//
// Deleting an already-trashed document is a no-op rather than an error: the
// deletion timestamp is what the retention window is measured from, and
// re-stamping it would silently extend the life of a paper already on its way
// out.
//
// Trashing a paper that sits in a shared collection takes it away from the
// collection's members too, so they are told.
func SoftDeleteDocument(id, byUserID string) error {
	shared, err := sharedCollectionsOfDocument(id)
	if err != nil {
		logging.Errorf("trash: shared collections of %s: %v", id, err)
	}
	res, err := DB.Exec(`
		UPDATE documents SET deleted_at = NOW(), deleted_by = $2, updated_at = NOW()
		WHERE id = $1 AND deleted_at IS NULL`, id, byUserID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		recordDocumentRemoved(id, byUserID, shared)
	}
	return nil
}

// RestoreDocument brings a document back out of the trash. Highlights, notes,
// tags, collection and reading progress come with it: they were never removed,
// only hidden along with the row they hang off.
func RestoreDocument(id string) error {
	_, err := DB.Exec(`
		UPDATE documents SET deleted_at = NULL, deleted_by = '', updated_at = NOW()
		WHERE id = $1`, id)
	return err
}

// trashColumns is the projection the trash view renders. Narrower than the
// library list: a trashed paper is a row to recognise and act on, not one to
// filter, sort or read metadata completeness off.
const trashColumns = `id, file_name, description, authors, collection,
	COALESCE(venue, ''), COALESCE(pub_year, ''), page_count,
	COALESCE(pdf_blob_name, ''), deleted_at, COALESCE(deleted_by, ''), created_at`

func scanTrashRows(rows *sql.Rows) ([]TrashedDocument, error) {
	defer rows.Close()
	var out []TrashedDocument
	for rows.Next() {
		var d TrashedDocument
		if err := rows.Scan(&d.ID, &d.FileName, &d.Description, &d.Authors, &d.Collection,
			&d.Venue, &d.PubYear, &d.PageCount, &d.PDFBlobName,
			&d.DeletedAt, &d.DeletedBy, &d.CreatedAt); err != nil {
			return nil, err
		}
		d.Document.DeletedAt = &d.DeletedAt
		d.Document.DeletedBy = d.DeletedBy
		out = append(out, d)
	}
	return out, rows.Err()
}

// ListTrashedDocuments returns the user's trashed documents, most recently
// deleted first — the order a mistake is looked for in.
func ListTrashedDocuments(userID string) ([]TrashedDocument, error) {
	rows, err := DB.Query(`SELECT `+trashColumns+`
		FROM documents
		WHERE user_id = $1 AND deleted_at IS NOT NULL
		ORDER BY deleted_at DESC`, userID)
	if err != nil {
		return nil, err
	}
	return scanTrashRows(rows)
}

// CountTrashedDocuments is ListTrashedDocuments' count, for the sidebar badge.
func CountTrashedDocuments(userID string) (int, error) {
	var n int
	err := DB.QueryRow(`SELECT COUNT(*) FROM documents
		WHERE user_id = $1 AND deleted_at IS NOT NULL`, userID).Scan(&n)
	return n, err
}

// PurgeDocument is the hard delete: the row goes, and everything hanging off it
// goes with it through ON DELETE CASCADE. Kept for the reaper, for "delete
// permanently", and for account deletion, which must take the trash too.
//
// The caller is responsible for enqueuing the Qdrant and blob cleanup, which is
// the same contract the old DeleteDocument had.
func PurgeDocument(id string) error {
	_, err := DB.Exec(`DELETE FROM documents WHERE id = $1`, id)
	return err
}

// ReapableDocument is what the reaper needs to purge one document: the id, and
// the blob name the cleanup queue will reap alongside its chunks.
type ReapableDocument struct {
	ID          string
	UserID      string
	FileName    string
	PDFBlobName string
}

// ListExpiredTrash returns the documents whose retention window has run out.
// Bounded by limit so one tick of the reaper cannot try to purge a whole
// library at once.
func ListExpiredTrash(retention time.Duration, limit int) ([]ReapableDocument, error) {
	rows, err := DB.Query(`
		SELECT id, user_id, file_name, COALESCE(pdf_blob_name, '')
		FROM documents
		WHERE deleted_at IS NOT NULL AND deleted_at < NOW() - $1::interval
		ORDER BY deleted_at
		LIMIT $2`, intervalString(retention), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ReapableDocument
	for rows.Next() {
		var d ReapableDocument
		if err := rows.Scan(&d.ID, &d.UserID, &d.FileName, &d.PDFBlobName); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// intervalString renders a duration as a Postgres interval literal. Seconds
// keeps it exact for the short retentions a test or a self-hoster might set,
// without the rounding a day-granular literal would impose.
func intervalString(d time.Duration) string {
	secs := int64(d / time.Second)
	if secs < 0 {
		secs = 0
	}
	return strconv.FormatInt(secs, 10) + " seconds"
}

// ListTrashForPurge returns every trashed document a user owns, for "empty
// trash". Same shape as the reaper's list, because the work is the same.
func ListTrashForPurge(userID string) ([]ReapableDocument, error) {
	rows, err := DB.Query(`
		SELECT id, user_id, file_name, COALESCE(pdf_blob_name, '')
		FROM documents
		WHERE user_id = $1 AND deleted_at IS NOT NULL`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ReapableDocument
	for rows.Next() {
		var d ReapableDocument
		if err := rows.Scan(&d.ID, &d.UserID, &d.FileName, &d.PDFBlobName); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// DefaultTrashRetentionDays is how long a deleted paper stays restorable when
// TRASH_RETENTION_DAYS says nothing. Thirty days is long enough that a mistake
// noticed a few weeks later is still recoverable, and short enough that a
// library's storage does not quietly double.
const DefaultTrashRetentionDays = 30

// TrashRetention reads the retention window from TRASH_RETENTION_DAYS.
//
// A value of 0 is honoured and means "purge on the next reaper tick" — an
// operator who wants deletion to stay immediate can have it, and still gets the
// undo toast, which restores well within one tick. Anything unparseable or
// negative falls back to the default rather than failing: a misconfigured
// variable must not turn into either instant destruction or infinite retention.
func TrashRetention() time.Duration {
	days := DefaultTrashRetentionDays
	if v := strings.TrimSpace(os.Getenv("TRASH_RETENTION_DAYS")); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			days = n
		} else {
			logging.Infof("[trash] ignoring TRASH_RETENTION_DAYS=%q; using %d days", v, days)
		}
	}
	return time.Duration(days) * 24 * time.Hour
}

// ListTrashedDocumentIDsInCollection returns the owner's trashed documents
// filed directly under path. Deleting a collection has to move these along
// with the live papers: left behind, they would restore into a collection
// that no longer exists and resurrect its name as a text-only ghost.
func ListTrashedDocumentIDsInCollection(ownerID, path string) ([]string, error) {
	rows, err := DB.Query(`
		SELECT id FROM documents
		WHERE user_id = $1 AND deleted_at IS NOT NULL AND collection = $2`, ownerID, path)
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

// RefileTrashedDocument moves a document that is in the trash to another
// collection — path text, legacy collection_id and membership row together —
// so it restores into a collection that exists. The live-library writers all
// skip trashed rows on purpose; this is the one place that must not.
func RefileTrashedDocument(docID, path, collectionID string) error {
	tx, err := DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	var colID any
	if collectionID != "" {
		colID = collectionID
	}
	res, err := tx.Exec(`
		UPDATE documents SET collection = $2, collection_id = $3, updated_at = NOW()
		WHERE id = $1 AND deleted_at IS NOT NULL`, docID, path, colID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil // restored in the meantime; the live paths own it now
	}
	if _, err := tx.Exec(`DELETE FROM document_collections WHERE document_id = $1`, docID); err != nil {
		return err
	}
	if collectionID != "" {
		if _, err := tx.Exec(`INSERT INTO document_collections (document_id, collection_id) VALUES ($1, $2)`, docID, collectionID); err != nil {
			return err
		}
	}
	return tx.Commit()
}
