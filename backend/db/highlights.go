package db

import (
	"database/sql"
	"errors"
	"time"
)

// Highlight is a user-created text annotation on a PDF page.
type Highlight struct {
	ID           string `json:"id"`
	UserID       string `json:"user_id"`
	DocumentID   string `json:"document_id"`
	SelectedText string `json:"selected_text"`
	Color        string `json:"color"`
	// Style is how the annotation is drawn over its text: a translucent fill
	// ("highlight"), a rule under it ("underline"), a line through it
	// ("strikethrough"), or an outline around it ("box").
	Style         string    `json:"style"`
	Note          string    `json:"note"`
	PageNumber    int       `json:"page_number"`
	ContextBefore string    `json:"context_before"`
	ContextAfter  string    `json:"context_after"`
	UserName      string    `json:"user_name"`
	UserAvatar    string    `json:"user_avatar"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

var allowedHighlightColors = map[string]bool{
	"amber": true, "teal": true, "blue": true,
	"purple": true, "red": true, "green": true,
}

var allowedHighlightStyles = map[string]bool{
	"highlight": true, "underline": true, "strikethrough": true, "box": true,
}

const (
	defaultHighlightColor = "amber"
	defaultHighlightStyle = "highlight"
)

// normalize clamps colour and style to the values the renderer knows how to
// draw, so a stale client can never write a row that shows up as nothing.
func (h *Highlight) normalize() {
	if !allowedHighlightColors[h.Color] {
		h.Color = defaultHighlightColor
	}
	if !allowedHighlightStyles[h.Style] {
		h.Style = defaultHighlightStyle
	}
}

// CreateHighlight inserts a new highlight and populates ID, CreatedAt, UpdatedAt.
func CreateHighlight(h *Highlight) error {
	h.normalize()
	return DB.QueryRow(`
		INSERT INTO highlights (user_id, document_id, selected_text, color, style, note, page_number, context_before, context_after, user_name, user_avatar)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
		RETURNING id, created_at, updated_at
	`, h.UserID, h.DocumentID, h.SelectedText, h.Color, h.Style, h.Note, h.PageNumber, h.ContextBefore, h.ContextAfter, h.UserName, h.UserAvatar,
	).Scan(&h.ID, &h.CreatedAt, &h.UpdatedAt)
}

// ListHighlightsByDocument returns all highlights for a document owned by userID,
// ordered by page number then creation time.
func ListHighlightsByDocument(docID, userID string) ([]Highlight, error) {
	rows, err := DB.Query(`
		SELECT id, user_id, document_id, selected_text, color, style, note, page_number,
		       context_before, context_after, user_name, user_avatar, created_at, updated_at
		FROM highlights
		WHERE document_id = $1 AND user_id = $2
		ORDER BY page_number ASC, created_at ASC
	`, docID, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Highlight
	for rows.Next() {
		var h Highlight
		if err := rows.Scan(
			&h.ID, &h.UserID, &h.DocumentID, &h.SelectedText, &h.Color, &h.Style, &h.Note,
			&h.PageNumber, &h.ContextBefore, &h.ContextAfter, &h.UserName, &h.UserAvatar,
			&h.CreatedAt, &h.UpdatedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// ListSharedHighlights returns the highlights on a document that readerID may
// see through sharing: their own, and those of the people they share a
// collection holding the paper with (its owner and members). A collection
// holds the paper when the paper is filed in it or in one of its
// sub-collections, the same reach that grants access. Someone who holds the
// paper through another collection, or who has left or been removed, is not
// among them. Callers check that readerID may read the document first.
func ListSharedHighlights(docID, readerID string) ([]Highlight, error) {
	rows, err := DB.Query(`
		WITH RECURSIVE direct AS (
			SELECT collection_id AS id FROM document_collections WHERE document_id = $1
			UNION
			SELECT collection_id FROM documents
			WHERE id = $1 AND deleted_at IS NULL AND collection_id IS NOT NULL
		), up AS (
			SELECT c.id, c.parent_id, 1 AS depth
			FROM collections c WHERE c.id IN (SELECT id FROM direct)
			UNION ALL
			SELECT c.id, c.parent_id, up.depth + 1
			FROM collections c JOIN up ON c.id = up.parent_id
			WHERE up.depth < $3
		), shared AS (
			SELECT c.id FROM collections c
			WHERE c.id IN (SELECT id FROM up)
			  AND (c.owner_id = $2 OR EXISTS (
			      SELECT 1 FROM collection_members cm
			      WHERE cm.collection_id = c.id AND cm.user_id = $2
			        AND cm.permission IN ('read', 'write')))
		), peers AS (
			SELECT owner_id AS user_id FROM collections WHERE id IN (SELECT id FROM shared)
			UNION
			SELECT user_id FROM collection_members
			WHERE collection_id IN (SELECT id FROM shared) AND permission IN ('read', 'write')
		)
		SELECT id, user_id, document_id, selected_text, color, style, note, page_number,
		       context_before, context_after, user_name, user_avatar, created_at, updated_at
		FROM highlights
		WHERE document_id = $1
		  AND (user_id = $2 OR user_id IN (SELECT user_id FROM peers))
		ORDER BY page_number ASC, created_at ASC
	`, docID, readerID, MaxCollectionDepth)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Highlight
	for rows.Next() {
		var h Highlight
		if err := rows.Scan(
			&h.ID, &h.UserID, &h.DocumentID, &h.SelectedText, &h.Color, &h.Style, &h.Note,
			&h.PageNumber, &h.ContextBefore, &h.ContextAfter, &h.UserName, &h.UserAvatar,
			&h.CreatedAt, &h.UpdatedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// ListHighlightsByDocumentAllUsers returns highlights from ALL users for a
// document, whoever may see them: for the owner's own bookkeeping (such as
// counting what a merge would strand), never to show to a reader.
func ListHighlightsByDocumentAllUsers(docID string) ([]Highlight, error) {
	rows, err := DB.Query(`
		SELECT id, user_id, document_id, selected_text, color, style, note, page_number,
		       context_before, context_after, user_name, user_avatar, created_at, updated_at
		FROM highlights
		WHERE document_id = $1
		ORDER BY page_number ASC, created_at ASC
	`, docID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Highlight
	for rows.Next() {
		var h Highlight
		if err := rows.Scan(
			&h.ID, &h.UserID, &h.DocumentID, &h.SelectedText, &h.Color, &h.Style, &h.Note,
			&h.PageNumber, &h.ContextBefore, &h.ContextAfter, &h.UserName, &h.UserAvatar,
			&h.CreatedAt, &h.UpdatedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// HighlightPatch is a partial update. A nil field is left as it is in the row,
// so a client that only recolours an annotation cannot blank its note, and one
// that predates styles cannot reset a strikethrough back to a fill.
type HighlightPatch struct {
	Color *string
	Style *string
	Note  *string
}

// UpdateHighlight applies a patch to a highlight owned by userID.
// Returns nil, nil when not found.
func UpdateHighlight(id, userID string, patch HighlightPatch) (*Highlight, error) {
	if patch.Color != nil && !allowedHighlightColors[*patch.Color] {
		c := defaultHighlightColor
		patch.Color = &c
	}
	if patch.Style != nil && !allowedHighlightStyles[*patch.Style] {
		st := defaultHighlightStyle
		patch.Style = &st
	}
	var h Highlight
	err := DB.QueryRow(`
		UPDATE highlights
		SET color = COALESCE($3, color),
		    style = COALESCE($4, style),
		    note  = COALESCE($5, note),
		    updated_at = NOW()
		WHERE id = $1 AND user_id = $2
		RETURNING id, user_id, document_id, selected_text, color, style, note, page_number,
		          context_before, context_after, user_name, user_avatar, created_at, updated_at
	`, id, userID, patch.Color, patch.Style, patch.Note).Scan(
		&h.ID, &h.UserID, &h.DocumentID, &h.SelectedText, &h.Color, &h.Style, &h.Note,
		&h.PageNumber, &h.ContextBefore, &h.ContextAfter, &h.UserName, &h.UserAvatar,
		&h.CreatedAt, &h.UpdatedAt,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return &h, err
}

// DeleteHighlight removes a highlight by ID for the given user.
// HighlightNoteBytes is the length of userID's highlight id's note, for
// judging how much an edit grows it; 0 when there is no such highlight.
func HighlightNoteBytes(id, userID string) (int64, error) {
	var n int64
	err := DB.QueryRow(`SELECT octet_length(note) FROM highlights WHERE id::text = $1 AND user_id = $2`, id, userID).Scan(&n)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return n, err
}

func DeleteHighlight(id, userID string) error {
	_, err := DB.Exec(`DELETE FROM highlights WHERE id = $1 AND user_id = $2`, id, userID)
	return err
}
