package db

import (
	"encoding/json"
	"time"
)

// ActivityEntry represents an action in a shared collection.
type ActivityEntry struct {
	ID           string          `json:"id"`
	CollectionID string          `json:"collection_id"`
	UserID       string          `json:"user_id"`
	UserName     string          `json:"user_name"`
	UserAvatar   string          `json:"user_avatar"`
	Action       string          `json:"action"`
	Detail       json.RawMessage `json:"detail"`
	CreatedAt    time.Time       `json:"created_at"`
}

// InsertActivity logs an action in a shared collection.
func InsertActivity(collectionID, userID, userName, userAvatar, action string, detail map[string]any) error {
	detailJSON, err := json.Marshal(detail)
	if err != nil {
		detailJSON = []byte("{}")
	}
	_, err = DB.Exec(`
		INSERT INTO collection_activity (collection_id, user_id, user_name, user_avatar, action, detail)
		VALUES ($1, $2, $3, $4, $5, $6)
	`, collectionID, userID, userName, userAvatar, action, detailJSON)
	if err != nil {
		return err
	}
	if OnInboxChanged != nil && (action == ActivityDocumentAdded || action == ActivityDocumentRemoved) {
		notifyInboxChanged(activityRecipients(collectionID, userID)...)
	}
	return nil
}

// OnInboxChanged, when set, is called with the accounts whose notification
// inbox just gained an entry, so open sessions can refresh it at once. The
// bootstrap wires it to the live event stream; db cannot import that package
// (it imports db).
var OnInboxChanged func(userIDs ...string)

func notifyInboxChanged(userIDs ...string) {
	if OnInboxChanged != nil && len(userIDs) > 0 {
		OnInboxChanged(userIDs...)
	}
}

// activityRecipients lists who sees an entry in this collection in their
// inbox: the collection's owner and the members of it or of any collection
// above it (membership reaches down the tree), less the actor. It mirrors the
// audience ListNotificationsForUser selects. Best-effort: a failed read only
// means the inbox catches up on its next refresh.
func activityRecipients(collectionID, actorID string) []string {
	rows, err := DB.Query(`
		WITH RECURSIVE above AS (
			SELECT id, parent_id FROM collections WHERE id = $1
			UNION
			SELECT c.id, c.parent_id FROM collections c JOIN above a ON c.id = a.parent_id
		)
		SELECT owner_id FROM collections WHERE id = $1 AND owner_id <> $2
		UNION
		SELECT cm.user_id FROM collection_members cm
		WHERE cm.collection_id IN (SELECT id FROM above) AND cm.user_id <> $2
	`, collectionID, actorID)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			out = append(out, id)
		}
	}
	return out
}

// ListActivity returns recent activity for a collection, newest first.
func ListActivity(collectionID string, limit int) ([]ActivityEntry, error) {
	if limit <= 0 {
		limit = 20
	}
	rows, err := DB.Query(`
		SELECT id, collection_id, user_id, user_name, user_avatar, action, detail, created_at
		FROM collection_activity
		WHERE collection_id = $1
		ORDER BY created_at DESC
		LIMIT $2
	`, collectionID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ActivityEntry
	for rows.Next() {
		var a ActivityEntry
		if err := rows.Scan(&a.ID, &a.CollectionID, &a.UserID, &a.UserName, &a.UserAvatar, &a.Action, &a.Detail, &a.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// ListNotificationsForUser returns recent paper activity (added, removed)
// across every collection the user owns or is a member of, newest first,
// excluding the user's own actions — an inbox that tells you what you just did
// yourself is noise.
//
// Entries at or before `after` (the inbox's clear marker) are left out; a zero
// `after` lists everything.
func ListNotificationsForUser(userID string, limit int, after time.Time) ([]ActivityEntry, error) {
	if limit <= 0 {
		limit = 40
	}
	rows, err := DB.Query(`
		SELECT a.id, a.collection_id, a.user_id, a.user_name, a.user_avatar, a.action, a.detail, a.created_at
		FROM collection_activity a
		WHERE a.user_id <> $1
		  AND `+inboxActivityFilter+`
		  AND ($3::timestamptz IS NULL OR a.created_at > $3)
		  AND (a.collection_id IN (SELECT id FROM collections WHERE owner_id = $1)
		       OR a.collection_id IN `+memberCollectionIDs+`)
		ORDER BY a.created_at DESC
		LIMIT $2
	`, userID, limit, nullableTime(after))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ActivityEntry
	for rows.Next() {
		var a ActivityEntry
		if err := rows.Scan(&a.ID, &a.CollectionID, &a.UserID, &a.UserName, &a.UserAvatar, &a.Action, &a.Detail, &a.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// CountNotificationsSince counts the notifications that arrived after the given
// instant. The badge has to be able to say "12" when the inbox only fetches the
// most recent handful, so this counts in the database rather than in the page.
// A zero `since` counts everything.
func CountNotificationsSince(userID string, since time.Time) (int, error) {
	var n int
	err := DB.QueryRow(`
		SELECT COUNT(*)
		FROM collection_activity a
		WHERE a.user_id <> $1
		  AND `+inboxActivityFilter+`
		  AND ($2::timestamptz IS NULL OR a.created_at > $2)
		  AND (a.collection_id IN (SELECT id FROM collections WHERE owner_id = $1)
		       OR a.collection_id IN `+memberCollectionIDs+`)
	`, userID, nullableTime(since)).Scan(&n)
	return n, err
}

// nullableTime maps the zero time to SQL NULL so a user who has never opened
// the inbox sees every notification as unread.
func nullableTime(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t
}
