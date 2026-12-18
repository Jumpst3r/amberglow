package db

import (
	"database/sql"
	"time"
)

// GetDocumentNotes returns the persisted Yjs state and markdown for a document.
// Returns empty values if no notes exist yet, or if the document is in the
// trash: a trashed paper's notes are kept for a restore but not served.
func GetDocumentNotes(docID string) (yjsState []byte, markdown string, updatedBy string, updatedAt time.Time, err error) {
	err = DB.QueryRow(`
		SELECT n.yjs_state, n.markdown, n.updated_by, n.updated_at
		FROM document_notes n
		JOIN documents d ON d.id = n.document_id AND d.deleted_at IS NULL
		WHERE n.document_id = $1
	`, docID).Scan(&yjsState, &markdown, &updatedBy, &updatedAt)
	if err == sql.ErrNoRows {
		return nil, "", "", time.Time{}, nil
	}
	return
}

// MaxNoteBytes is the most one document's notes may grow to: the Yjs state
// and the Markdown rendering together. Typed notes are far smaller; the cap
// bounds what one paper's notes can take in storage. Notes saved larger
// before the cap existed stay readable and can be saved again at their size
// or smaller; only growth past the cap is refused.
const MaxNoteBytes int64 = 2 << 20

// DocumentNotesBytes is how large a document's stored notes are (Yjs state
// and Markdown), 0 when it has none. Read without fetching the values.
func DocumentNotesBytes(docID string) (int64, error) {
	var n int64
	err := DB.QueryRow(`
		SELECT octet_length(yjs_state) + octet_length(markdown) FROM document_notes WHERE document_id = $1
	`, docID).Scan(&n)
	if err == sql.ErrNoRows {
		return 0, nil
	}
	return n, err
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
