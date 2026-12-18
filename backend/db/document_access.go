package db

import (
	"database/sql"

	"github.com/Jumpst3r/amberglow/backend/authz"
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
// trip, without loading the full document, listing its collections and
// resolving the membership of each in turn. Returns sql.ErrNoRows for an
// unknown document.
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

// DocumentAccess resolves what subject may do with a document under the rules
// in package authz. It is the one lookup behind every document permission
// check, so the API's routes, the notes socket, conversation follow-ups and
// public conversation links all agree on who may read a paper.
//
// A trashed document is out of reach for everyone, owner included: this is
// the check every access-gated read path shares, so gating it here is what
// keeps a paper in the trash out of the reader, the exports, the highlights,
// the notes and the per-paper chat. The trash's own handlers load the row
// directly, because they are the routes that are supposed to see it. An
// unknown document, or a failed lookup, is authz.None.
func DocumentAccess(subject authz.Subject, docID string) authz.Access {
	access, _ := documentAccessAndOwner(subject, docID)
	return access
}

// documentAccessAndOwner is DocumentAccess plus the document's uploader, ""
// when the document is unknown or the lookup failed.
func documentAccessAndOwner(subject authz.Subject, docID string) (authz.Access, string) {
	f, err := GetDocumentAccessFacts(docID, subject.UserID)
	if err != nil {
		return authz.None, ""
	}
	if f.Deleted {
		return authz.None, f.OwnerID
	}
	facts := authz.DocumentFacts{OwnerID: f.OwnerID, MemberPermission: f.MemberPermission}
	if f.OwnsCollection {
		facts.CollectionOwnerID = subject.UserID
	}
	return authz.DocumentAccess(subject, facts), f.OwnerID
}

// ReadableDocumentOwner returns the uploader of a document userID may read
// (DocumentAccess, without the admin override): the account its passages are
// indexed under, which is whom a search of that one paper must run as. ok is
// false for a missing, trashed or unreadable document.
func ReadableDocumentOwner(userID, docID string) (ownerID string, ok bool) {
	if userID == "" || docID == "" {
		return "", false
	}
	access, owner := documentAccessAndOwner(authz.Subject{UserID: userID}, docID)
	if !access.CanRead() || owner == "" {
		return "", false
	}
	return owner, true
}

// ReadableDocumentIDs reports which of ids userID may currently read
// (DocumentAccess, without the admin override). Missing, trashed and
// unreadable documents are absent from the result.
func ReadableDocumentIDs(userID string, ids []string) map[string]bool {
	out := make(map[string]bool, len(ids))
	if userID == "" {
		return out
	}
	subject := authz.Subject{UserID: userID}
	for _, id := range ids {
		if out[id] {
			continue
		}
		if DocumentAccess(subject, id).CanRead() {
			out[id] = true
		}
	}
	return out
}
