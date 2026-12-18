package db

import (
	"database/sql"
	"time"
)

// ConversationShareLink is a revocable, optionally expiring read-only link to
// one completed conversation. It never grants access to the owner's account.
type ConversationShareLink struct {
	ID             string `json:"id"`
	ConversationID string `json:"conversation_id"`
	// Token is recovered from its sealed copy (see link_tokens.go); "" when
	// it cannot be (sealed under a JWT_SECRET since replaced).
	Token     string     `json:"token"`
	CreatedBy string     `json:"created_by"`
	Revoked   bool       `json:"revoked"`
	CreatedAt time.Time  `json:"created_at"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
}

// conversationShareColumns are a link's columns in scanConversationShareLink's
// order: the sealed token and, for a row from before hashing, the plaintext.
const conversationShareColumns = `id, conversation_id, token_sealed, token, created_by, revoked, created_at, expires_at`

// conversationShareByToken matches a row by its token's hash, or a legacy
// row not converted yet by its plaintext. $1 is the hash, $2 the token.
const conversationShareByToken = `(token_hash = $1 OR (token_hash IS NULL AND token = $2))`

func scanConversationShareLink(row interface{ Scan(...any) error }) (*ConversationShareLink, error) {
	var link ConversationShareLink
	var sealed, legacy sql.NullString
	var expRaw sql.NullTime
	if err := row.Scan(&link.ID, &link.ConversationID, &sealed, &legacy, &link.CreatedBy,
		&link.Revoked, &link.CreatedAt, &expRaw); err != nil {
		return nil, err
	}
	link.Token = openLinkToken(linkPurposeConversationShare, sealed, legacy)
	link.ExpiresAt = nullTimePtr(expRaw)
	return &link, nil
}

// CreateConversationShareLink stores a new link: the token's hash to look it
// up by, and a sealed copy so the share menu can show it again.
func CreateConversationShareLink(conversationID, createdBy, token string, expiresAt *time.Time) (*ConversationShareLink, error) {
	link, err := scanConversationShareLink(DB.QueryRow(`
		INSERT INTO conversation_share_links (conversation_id, token_hash, token_sealed, created_by, expires_at)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING `+conversationShareColumns,
		conversationID, HashLinkToken(token), sealLinkToken(linkPurposeConversationShare, token), createdBy, expiresAt))
	if err != nil {
		return nil, err
	}
	link.Token = token
	return link, nil
}

func GetConversationShareLinkByToken(token string) (*ConversationShareLink, error) {
	if token == "" {
		return nil, nil
	}
	link, err := scanConversationShareLink(DB.QueryRow(`
		SELECT `+conversationShareColumns+`
		FROM conversation_share_links
		WHERE `+conversationShareByToken,
		HashLinkToken(token), token))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	link.Token = token
	return link, nil
}

// ListLiveConversationShareLinks returns the owner's unrevoked, unexpired links
// to one conversation, newest first.
func ListLiveConversationShareLinks(conversationID, ownerID string) ([]ConversationShareLink, error) {
	rows, err := DB.Query(`
		SELECT `+conversationShareColumns+`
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
		link, err := scanConversationShareLink(rows)
		if err != nil {
			return nil, err
		}
		links = append(links, *link)
	}
	return links, rows.Err()
}

// SetConversationShareLinkExpiry changes when a live link expires; nil keeps
// it until it is revoked. A revoked or already expired link is not revived:
// it reports sql.ErrNoRows, the same as a link the owner does not have.
func SetConversationShareLinkExpiry(id, ownerID string, expiresAt *time.Time) (*ConversationShareLink, error) {
	return scanConversationShareLink(DB.QueryRow(`
		UPDATE conversation_share_links
		SET expires_at = $3
		WHERE id = $1 AND created_by = $2 AND NOT revoked
		  AND (expires_at IS NULL OR expires_at > NOW())
		RETURNING `+conversationShareColumns,
		id, ownerID, expiresAt))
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
