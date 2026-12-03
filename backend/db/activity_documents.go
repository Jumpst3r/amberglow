package db

import (
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/logsafe"
)

// Collection activity kinds. Only the paper ones reach the notification inbox
// (see inboxActivityFilter); the rest still feed a collection's own activity
// list.
const (
	ActivityDocumentAdded   = "document_added"
	ActivityDocumentRemoved = "document_removed"
)

// inboxActivityFilter limits the inbox to papers arriving in and leaving a
// shared collection. Highlights, notes and membership changes are a running
// commentary on a collection, not something worth a badge on the bell: an
// active collaborator would bury the one event that changes what the
// collection holds under a dozen that do not.
const inboxActivityFilter = `a.action IN ('` + ActivityDocumentAdded + `', '` + ActivityDocumentRemoved + `')`

// sharedCollectionsOfDocument returns the collections a document directly sits
// in that are shared — that is, the collection itself or one above it has a
// member. Those are the collections whose members should hear the paper left.
func sharedCollectionsOfDocument(docID string) ([]string, error) {
	rows, err := DB.Query(`
		WITH RECURSIVE up AS (
			SELECT m.collection_id AS leaf, c.id, c.parent_id
			FROM (
				SELECT collection_id FROM document_collections WHERE document_id = $1
				UNION
				SELECT collection_id FROM documents WHERE id = $1 AND collection_id IS NOT NULL AND deleted_at IS NULL
			) m JOIN collections c ON c.id = m.collection_id
			UNION
			SELECT up.leaf, p.id, p.parent_id FROM collections p JOIN up ON p.id = up.parent_id
		)
		SELECT DISTINCT up.leaf::text FROM up
		WHERE EXISTS (SELECT 1 FROM collection_members cm WHERE cm.collection_id = up.id)
	`, docID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// recordDocumentRemoved logs that a paper left each of the given shared
// collections. actorID is who removed it; an empty actor falls back to the
// paper's owner, the only person who can move it.
//
// Best-effort: the removal has already happened, and failing it over a missing
// activity row would be the wrong way round.
func recordDocumentRemoved(docID, actorID string, collectionIDs []string) {
	if len(collectionIDs) == 0 {
		return
	}
	var owner, name string
	if err := DB.QueryRow(`
		SELECT user_id, COALESCE(NULLIF(description, ''), file_name) FROM documents WHERE id = $1
	`, docID).Scan(&owner, &name); err != nil {
		logging.Errorf("activity: reading removed document %s: %v", docID, err)
		return
	}
	if actorID == "" {
		actorID = owner
	}
	var actorName, avatar string
	_ = DB.QueryRow(`
		SELECT COALESCE(NULLIF(display_name, ''), user_id), COALESCE(avatar_url, '') FROM users WHERE user_id = $1
	`, actorID).Scan(&actorName, &avatar)
	if actorName == "" {
		actorName = actorID
	}
	for _, colID := range collectionIDs {
		if err := InsertActivity(colID, actorID, actorName, avatar, ActivityDocumentRemoved, map[string]any{
			"document_id": docID, "document_name": name,
		}); err != nil {
			logging.Errorf("activity: logging removal of %s by %s: %v", docID, logsafe.User(actorID), err)
		}
	}
}
