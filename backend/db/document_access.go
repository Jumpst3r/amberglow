package db

import (
	"database/sql"
)

// DocumentAccessFacts is what a permission check needs to know about one
// document from the caller's side: who uploaded it, whether it is in the trash,
// whether the caller owns a collection it is filed in, and the strongest
// membership the caller holds on any of those collections or their ancestors.
type DocumentAccessFacts struct {
	OwnerID string
	Deleted bool
	// OwnsCollection is true when userID owns one of the collections the
	// document is filed in (directly, not through an ancestor).
	OwnsCollection bool
	// MemberPermission is "write", "read" or "" — the strongest membership
	// userID holds on a collection holding the document, or on one above it.
	MemberPermission string
}

// GetDocumentAccessFacts answers a document permission check in one round
// trip. It replaces loading the full document (abstract, BibTeX, creators and
// collection paths), listing its collections, and resolving the membership of
// each collection in turn — the shape every detail-pane read used to pay
// before doing its own work. Returns sql.ErrNoRows for an unknown document.
func GetDocumentAccessFacts(docID, userID string) (DocumentAccessFacts, error) {
	var f DocumentAccessFacts
	var perm sql.NullString
	err := DB.QueryRow(`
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
		)
		SELECT d.user_id, d.deleted_at IS NOT NULL,
		       EXISTS (SELECT 1 FROM collections c
		               WHERE c.id IN (SELECT id FROM direct) AND c.owner_id = $2),
		       (SELECT MAX(cm.permission) FROM collection_members cm
		        JOIN up ON up.id = cm.collection_id
		        WHERE cm.user_id = $2 AND cm.permission IN ('read', 'write'))
		FROM documents d WHERE d.id = $1
	`, docID, userID, MaxCollectionDepth).Scan(&f.OwnerID, &f.Deleted, &f.OwnsCollection, &perm)
	if err != nil {
		return f, err
	}
	// 'write' sorts after 'read', so MAX() is the strongest permission held.
	f.MemberPermission = perm.String
	return f, nil
}
