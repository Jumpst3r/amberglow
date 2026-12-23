package db

import (
	"encoding/json"
	"time"

	"github.com/lib/pq"
)

// Everything an account holds, gathered for a takeout file.
//
// The queries here are deliberately whole-library rather than per-document:
// an export walks the same rows a page view would, but all of them at once, and
// a per-document round trip would turn a 500-paper library into 1500 queries.
//
// Trashed documents are left out, matching every other read path — a paper in
// the trash is one the reader has already said they do not want.

// ExportedHighlight is a highlight as it appears in a takeout file. It drops
// the denormalized author name and avatar, which are display details of a
// shared collection rather than anything the owner wrote.
type ExportedHighlight struct {
	ID            string    `json:"id"`
	DocumentID    string    `json:"document_id"`
	SelectedText  string    `json:"selected_text"`
	Color         string    `json:"color"`
	Style         string    `json:"style"`
	Note          string    `json:"note"`
	PageNumber    int       `json:"page_number"`
	ContextBefore string    `json:"context_before"`
	ContextAfter  string    `json:"context_after"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// ExportedNote is one document's notes pane, as markdown. The Yjs state is
// omitted: it is a CRDT snapshot that only this app's editor can read, and the
// markdown beside it is the same text in a form anything can open.
type ExportedNote struct {
	DocumentID string    `json:"document_id"`
	Markdown   string    `json:"markdown"`
	UpdatedBy  string    `json:"updated_by"`
	UpdatedAt  time.Time `json:"updated_at"`
}

// ExportedConversation is one question and its answer, follow-ups included.
type ExportedConversation struct {
	ID                   string          `json:"id"`
	Query                string          `json:"query"`
	RewrittenQuery       string          `json:"rewritten_query,omitempty"`
	Answer               string          `json:"answer,omitempty"`
	StructuredAnswer     string          `json:"structured_answer,omitempty"`
	Sources              json.RawMessage `json:"sources"`
	Error                string          `json:"error,omitempty"`
	ParentConversationID string          `json:"parent_conversation_id,omitempty"`
	// About is what the question was asked about, when the reader pointed
	// at it (conversation.About).
	About     json.RawMessage `json:"about,omitempty"`
	CreatedAt time.Time       `json:"created_at"`
}

// ListHighlightsByUser returns every highlight the user made on a document that
// is still in their library.
func ListHighlightsByUser(userID string) ([]ExportedHighlight, error) {
	rows, err := DB.Query(`
		SELECT h.id, h.document_id, h.selected_text, h.color, h.style,
		       COALESCE(h.note, ''), h.page_number,
		       COALESCE(h.context_before, ''), COALESCE(h.context_after, ''),
		       COALESCE(h.created_at, h.updated_at, NOW()),
		       COALESCE(h.updated_at, h.created_at, NOW())
		FROM highlights h
		JOIN documents d ON d.id = h.document_id
		WHERE h.user_id = $1 AND d.deleted_at IS NULL
		ORDER BY h.document_id, h.page_number, h.created_at
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []ExportedHighlight{}
	for rows.Next() {
		var h ExportedHighlight
		if err := rows.Scan(&h.ID, &h.DocumentID, &h.SelectedText, &h.Color, &h.Style,
			&h.Note, &h.PageNumber, &h.ContextBefore, &h.ContextAfter,
			&h.CreatedAt, &h.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// ListNotesByUser returns the notes pane of every document in the user's
// library. Notes on a shared collection's papers are included when the user
// owns the collection: they are part of what that account holds.
func ListNotesByUser(userID string) ([]ExportedNote, error) {
	rows, err := DB.Query(`
		SELECT n.document_id, COALESCE(n.markdown, ''), COALESCE(n.updated_by, ''), n.updated_at
		FROM document_notes n
		JOIN documents d ON d.id = n.document_id
		WHERE d.deleted_at IS NULL
		  AND (d.user_id = $1
		       OR EXISTS (SELECT 1 FROM document_collections dc JOIN collections c ON c.id = dc.collection_id
		                  WHERE dc.document_id = d.id AND c.owner_id = $1))
		  AND COALESCE(n.markdown, '') <> ''
		ORDER BY n.document_id
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []ExportedNote{}
	for rows.Next() {
		var n ExportedNote
		if err := rows.Scan(&n.DocumentID, &n.Markdown, &n.UpdatedBy, &n.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// ListConversationsFullByUser returns every conversation the user has had,
// answers and sources included. Unlike ListConversationsByUser this keeps
// follow-ups, which carry a parent id so the thread can be rebuilt.
//
// parent_conversation_id is a UUID column, so it is cast to text before the
// COALESCE: coalescing a uuid with the empty string makes Postgres parse the
// string as a uuid and fails the whole query. created_at can be NULL on old
// rows, which a time.Time cannot hold.
func ListConversationsFullByUser(email string) ([]ExportedConversation, error) {
	rows, err := DB.Query(`
		SELECT id, query, COALESCE(rewritten_query, ''), COALESCE(answer, ''),
		       COALESCE(structured_answer, ''), sources, COALESCE(error, ''),
		       COALESCE(parent_conversation_id::text, ''), COALESCE(created_at, NOW()), about
		FROM conversations
		WHERE user_email = $1
		ORDER BY created_at
	`, email)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []ExportedConversation{}
	for rows.Next() {
		var c ExportedConversation
		var about []byte
		if err := rows.Scan(&c.ID, &c.Query, &c.RewrittenQuery, &c.Answer,
			&c.StructuredAnswer, &c.Sources, &c.Error,
			&c.ParentConversationID, &c.CreatedAt, &about); err != nil {
			return nil, err
		}
		if len(about) > 0 {
			c.About = about
		}
		if c.Sources == nil {
			c.Sources = json.RawMessage("[]")
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// DocumentExportExtras are the per-document fields the library list leaves
// out (see ListDocumentsWithVersion) but a takeout file needs.
type DocumentExportExtras struct {
	Abstract    string
	CitationKey string
	// BlobName is the stored PDF, "" when the paper has none.
	BlobName string
}

// ListDocumentExportExtras returns DocumentExportExtras for each of ids, in
// one query rather than one per paper.
func ListDocumentExportExtras(ids []string) (map[string]DocumentExportExtras, error) {
	out := make(map[string]DocumentExportExtras, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := DB.Query(`
		SELECT id::text, COALESCE(abstract, ''), COALESCE(citation_key, ''), COALESCE(pdf_blob_name, '')
		FROM documents
		WHERE id::text = ANY($1) AND deleted_at IS NULL
	`, pq.Array(ids))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var e DocumentExportExtras
		if err := rows.Scan(&id, &e.Abstract, &e.CitationKey, &e.BlobName); err != nil {
			return nil, err
		}
		out[id] = e
	}
	return out, rows.Err()
}
