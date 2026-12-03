package db

import (
	"database/sql"
	"time"
)

// ConversationShareLink is a revocable, optionally expiring read-only link to
// one completed conversation. It never grants access to the owner's account.
type ConversationShareLink struct {
	ID             string     `json:"id"`
	ConversationID string     `json:"conversation_id"`
	Token          string     `json:"token"`
	CreatedBy      string     `json:"created_by"`
	Revoked        bool       `json:"revoked"`
	CreatedAt      time.Time  `json:"created_at"`
	ExpiresAt      *time.Time `json:"expires_at,omitempty"`
}

func CreateConversationShareLink(conversationID, createdBy, token string, expiresAt *time.Time) (*ConversationShareLink, error) {
	var link ConversationShareLink
	var expRaw sql.NullTime
	err := DB.QueryRow(`
		INSERT INTO conversation_share_links (conversation_id, token, created_by, expires_at)
		VALUES ($1, $2, $3, $4)
		RETURNING id, conversation_id, token, created_by, revoked, created_at, expires_at
	`, conversationID, token, createdBy, expiresAt).Scan(
		&link.ID, &link.ConversationID, &link.Token, &link.CreatedBy,
		&link.Revoked, &link.CreatedAt, &expRaw,
	)
	if err != nil {
		return nil, err
	}
	link.ExpiresAt = nullTimePtr(expRaw)
	return &link, nil
}

func GetConversationShareLinkByToken(token string) (*ConversationShareLink, error) {
	var link ConversationShareLink
	var expRaw sql.NullTime
	err := DB.QueryRow(`
		SELECT id, conversation_id, token, created_by, revoked, created_at, expires_at
		FROM conversation_share_links
		WHERE token = $1
	`, token).Scan(
		&link.ID, &link.ConversationID, &link.Token, &link.CreatedBy,
		&link.Revoked, &link.CreatedAt, &expRaw,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	link.ExpiresAt = nullTimePtr(expRaw)
	return &link, nil
}

// ListLiveConversationShareLinks returns the owner's unrevoked, unexpired links
// to one conversation, newest first.
func ListLiveConversationShareLinks(conversationID, ownerID string) ([]ConversationShareLink, error) {
	rows, err := DB.Query(`
		SELECT id, conversation_id, token, created_by, revoked, created_at, expires_at
		FROM conversation_share_links
		WHERE conversation_id = $1 AND created_by = $2 AND NOT revoked
		  AND (expires_at IS NULL OR expires_at > NOW())
		ORDER BY created_at DESC
	`, conversationID, ownerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	links := []ConversationShareLink{}
	for rows.Next() {
		var link ConversationShareLink
		var expRaw sql.NullTime
		if err := rows.Scan(&link.ID, &link.ConversationID, &link.Token, &link.CreatedBy,
			&link.Revoked, &link.CreatedAt, &expRaw); err != nil {
			return nil, err
		}
		link.ExpiresAt = nullTimePtr(expRaw)
		links = append(links, link)
	}
	return links, rows.Err()
}

// SetConversationShareLinkExpiry changes when a live link expires; nil keeps
// it until it is revoked. A revoked or already expired link is not revived:
// it reports sql.ErrNoRows, the same as a link the owner does not have.
func SetConversationShareLinkExpiry(id, ownerID string, expiresAt *time.Time) (*ConversationShareLink, error) {
	var link ConversationShareLink
	var expRaw sql.NullTime
	err := DB.QueryRow(`
		UPDATE conversation_share_links
		SET expires_at = $3
		WHERE id = $1 AND created_by = $2 AND NOT revoked
		  AND (expires_at IS NULL OR expires_at > NOW())
		RETURNING id, conversation_id, token, created_by, revoked, created_at, expires_at
	`, id, ownerID, expiresAt).Scan(
		&link.ID, &link.ConversationID, &link.Token, &link.CreatedBy,
		&link.Revoked, &link.CreatedAt, &expRaw,
	)
	if err != nil {
		return nil, err
	}
	link.ExpiresAt = nullTimePtr(expRaw)
	return &link, nil
}

func (link *ConversationShareLink) IsExpired() bool {
	return link.ExpiresAt != nil && time.Now().After(*link.ExpiresAt)
}

func (link *ConversationShareLink) IsLive() bool {
	return !link.Revoked && !link.IsExpired()
}

func RevokeConversationShareLink(id, ownerID string) error {
	result, err := DB.Exec(`
		UPDATE conversation_share_links
		SET revoked = TRUE
		WHERE id = $1 AND created_by = $2
	`, id, ownerID)
	if err != nil {
		return err
	}
	count, _ := result.RowsAffected()
	if count == 0 {
		return sql.ErrNoRows
	}
	return nil
}
