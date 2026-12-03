package db

import (
	"database/sql"
	"time"
)

// GetDocumentNotes returns the persisted Yjs state and markdown for a document.
// Returns empty values if no notes exist yet.
func GetDocumentNotes(docID string) (yjsState []byte, markdown string, updatedBy string, updatedAt time.Time, err error) {
	err = DB.QueryRow(`
		SELECT yjs_state, markdown, updated_by, updated_at
		FROM document_notes WHERE document_id = $1
	`, docID).Scan(&yjsState, &markdown, &updatedBy, &updatedAt)
	if err == sql.ErrNoRows {
		return nil, "", "", time.Time{}, nil
	}
	return
}

// UpsertDocumentNotes inserts or updates the notes for a document.
func UpsertDocumentNotes(docID, updatedBy string, yjsState []byte, markdown string) error {
	_, err := DB.Exec(`
		INSERT INTO document_notes (document_id, yjs_state, markdown, updated_by, updated_at)
		VALUES ($1, $2, $3, $4, NOW())
		ON CONFLICT (document_id) DO UPDATE
		SET yjs_state = EXCLUDED.yjs_state,
		    markdown = EXCLUDED.markdown,
		    updated_by = EXCLUDED.updated_by,
		    updated_at = NOW()
	`, docID, yjsState, markdown, updatedBy)
	return err
}
