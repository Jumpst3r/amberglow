package db

import (
	"database/sql"
	"time"
)

// OwnedShareLink is one live public link an account made, of either kind,
// named by what it opens: the question of a conversation or the name of a
// collection. It carries no token: the list is for revoking, not sharing.
type OwnedShareLink struct {
	ID string `json:"id"`
	// Kind is "conversation" or "collection"; each kind is revoked through
	// its own route.
	Kind      string     `json:"kind"`
	TargetID  string     `json:"target_id"`
	Title     string     `json:"title"`
	CreatedAt time.Time  `json:"created_at"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
}

// ListLiveShareLinksByOwner returns every unrevoked, unexpired link the
// account made, to conversations and to collections, newest first.
func ListLiveShareLinksByOwner(ownerID string) ([]OwnedShareLink, error) {
	rows, err := DB.Query(`
		SELECT l.id, 'conversation', c.id::text, c.query, l.created_at, l.expires_at
		FROM conversation_share_links l
		JOIN conversations c ON c.id = l.conversation_id
		WHERE l.created_by = $1 AND NOT l.revoked
		  AND (l.expires_at IS NULL OR l.expires_at > NOW())
		UNION ALL
		SELECT l.id, 'collection', col.id::text, col.name, l.created_at, l.expires_at
		FROM collection_share_links l
		JOIN collections col ON col.id = l.collection_id
		WHERE l.created_by = $1 AND NOT l.revoked
		  AND (l.expires_at IS NULL OR l.expires_at > NOW())
		ORDER BY 5 DESC
	`, ownerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	links := []OwnedShareLink{}
	for rows.Next() {
		var l OwnedShareLink
		var created sql.NullTime
		var expRaw sql.NullTime
		if err := rows.Scan(&l.ID, &l.Kind, &l.TargetID, &l.Title, &created, &expRaw); err != nil {
			return nil, err
		}
		if created.Valid {
			l.CreatedAt = created.Time
		}
		l.ExpiresAt = nullTimePtr(expRaw)
		links = append(links, l)
	}
	return links, rows.Err()
}
