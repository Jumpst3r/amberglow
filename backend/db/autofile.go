package db

import (
	"database/sql"
	"time"

	"github.com/lib/pq"
)

// Auto-file modes, stored per account in user_preferences.auto_file_mode.
const (
	// AutoFileOff disables the import-time classifier everywhere.
	AutoFileOff = "off"
	// AutoFileSuggest pre-fills a destination where the reader is choosing
	// one, and records a one-click suggestion for papers nobody looked at
	// without moving them.
	AutoFileSuggest = "suggest"
	// AutoFileOn additionally files unattended imports when the classifier
	// is confident and the destination is one of the reader's own
	// collections.
	AutoFileOn = "on"
)

// ValidAutoFileMode reports whether mode is one of the stored values.
func ValidAutoFileMode(mode string) bool {
	return mode == AutoFileOff || mode == AutoFileSuggest || mode == AutoFileOn
}

// GetAutoFileMode returns the account's auto-file mode. An account that never
// saved one, or a failed lookup, reads as AutoFileSuggest: the mode that never
// moves a paper on its own.
func GetAutoFileMode(userEmail string) string {
	if DB == nil || userEmail == "" {
		return AutoFileSuggest
	}
	var mode string
	err := DB.QueryRow(
		`SELECT auto_file_mode FROM user_preferences WHERE user_id = $1`, userEmail,
	).Scan(&mode)
	if err != nil || !ValidAutoFileMode(mode) {
		return AutoFileSuggest
	}
	return mode
}

// SetAutoFileMode stores the account's auto-file mode.
func SetAutoFileMode(userEmail, mode string) error {
	_, err := DB.Exec(`
		INSERT INTO user_preferences (user_id, auto_file_mode)
		VALUES ($1, $2)
		ON CONFLICT (user_id) DO UPDATE SET auto_file_mode = $2
	`, userEmail, mode)
	return err
}

// Auto-file record statuses (document_autofile.status).
const (
	AutoFileStatusFiled     = "filed"
	AutoFileStatusSuggested = "suggested"
	AutoFileStatusAccepted  = "accepted"
	AutoFileStatusReverted  = "reverted"
	AutoFileStatusDismissed = "dismissed"
)

// DocumentAutofile is one paper's auto-filing decision.
type DocumentAutofile struct {
	DocumentID   string
	CollectionID string // empty when the collection has since been deleted
	Confidence   string
	Shared       bool
	Status       string
	Route        string
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// UpsertDocumentAutofile records a decision, replacing any earlier one for
// the same paper.
func UpsertDocumentAutofile(rec DocumentAutofile) error {
	_, err := DB.Exec(`
		INSERT INTO document_autofile (document_id, collection_id, confidence, shared, status, route)
		VALUES ($1, NULLIF($2, '')::uuid, $3, $4, $5, $6)
		ON CONFLICT (document_id) DO UPDATE SET
			collection_id = EXCLUDED.collection_id,
			confidence    = EXCLUDED.confidence,
			shared        = EXCLUDED.shared,
			status        = EXCLUDED.status,
			route         = EXCLUDED.route,
			updated_at    = NOW()
	`, rec.DocumentID, rec.CollectionID, rec.Confidence, rec.Shared, rec.Status, rec.Route)
	return err
}

// GetDocumentAutofile returns the paper's decision, or nil when there is none.
func GetDocumentAutofile(documentID string) (*DocumentAutofile, error) {
	var rec DocumentAutofile
	var collectionID sql.NullString
	err := DB.QueryRow(`
		SELECT document_id, collection_id, confidence, shared, status, route, created_at, updated_at
		FROM document_autofile WHERE document_id = $1
	`, documentID).Scan(&rec.DocumentID, &collectionID, &rec.Confidence, &rec.Shared,
		&rec.Status, &rec.Route, &rec.CreatedAt, &rec.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rec.CollectionID = collectionID.String
	return &rec, nil
}

// SetDocumentAutofileStatus moves a decision to a new status. It only
// transitions from one of the statuses in from, so a stale client cannot
// resurrect a suggestion the reader already dealt with. It reports whether a
// row changed.
func SetDocumentAutofileStatus(documentID, status string, from ...string) (bool, error) {
	res, err := DB.Exec(`
		UPDATE document_autofile SET status = $2, updated_at = NOW()
		WHERE document_id = $1 AND status = ANY($3)
	`, documentID, status, pq.Array(from))
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// MarkAutofileOverridden records that the reader moved an auto-filed or
// suggested paper by hand, so the library stops offering Undo or the
// suggestion. Best-effort: it is called from every manual move.
func MarkAutofileOverridden(documentIDs []string) error {
	if len(documentIDs) == 0 || DB == nil {
		return nil
	}
	_, err := DB.Exec(`
		UPDATE document_autofile SET status = $2, updated_at = NOW()
		WHERE document_id = ANY($1::uuid[]) AND status IN ($3, $4)
	`, pq.Array(documentIDs), AutoFileStatusDismissed, AutoFileStatusFiled, AutoFileStatusSuggested)
	return err
}

// CollectionSample is what the classifier is told about one collection: a few
// recent titles from it and how many papers it holds. Collections have no
// description, so their contents are what give a name like "Ch2" meaning.
type CollectionSample struct {
	Titles []string
	Count  int
}

// CollectionSamples returns up to perCollection recent titles, and the paper
// count, for each collection id. Papers in the trash are left out. Collections
// with no papers are absent from the map.
func CollectionSamples(collectionIDs []string, perCollection int) (map[string]CollectionSample, error) {
	out := make(map[string]CollectionSample, len(collectionIDs))
	if len(collectionIDs) == 0 {
		return out, nil
	}
	rows, err := DB.Query(`
		WITH m AS (
			SELECT d.collection_id::text AS cid, d.id, d.description, d.file_name, d.created_at
			FROM documents d
			WHERE d.deleted_at IS NULL AND d.collection_id = ANY($1::uuid[])
			UNION
			SELECT dc.collection_id::text, d.id, d.description, d.file_name, d.created_at
			FROM document_collections dc JOIN documents d ON d.id = dc.document_id
			WHERE d.deleted_at IS NULL AND dc.collection_id = ANY($1::uuid[])
		), ranked AS (
			SELECT cid,
			       COALESCE(NULLIF(description, ''), file_name, '') AS title,
			       ROW_NUMBER() OVER (PARTITION BY cid ORDER BY created_at DESC) AS rn,
			       COUNT(*) OVER (PARTITION BY cid) AS n
			FROM m
		)
		SELECT cid, title, n FROM ranked WHERE rn <= $2 ORDER BY cid, rn
	`, pq.Array(collectionIDs), perCollection)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var cid, title string
		var n int
		if err := rows.Scan(&cid, &title, &n); err != nil {
			return nil, err
		}
		s := out[cid]
		s.Count = n
		if title != "" {
			s.Titles = append(s.Titles, title)
		}
		out[cid] = s
	}
	return out, rows.Err()
}
