package db

import (
	"database/sql"
	"encoding/json"
	"time"

	"github.com/lib/pq"
)

// ShareLink represents a reusable share link for a collection.
type ShareLink struct {
	ID           string `json:"id"`
	CollectionID string `json:"collection_id"`
	// Token is set only where the caller has it: on creation and on a lookup
	// by token. It is not stored (see link_tokens.go), so listed links have
	// none.
	Token      string    `json:"token,omitempty"`
	Permission string    `json:"permission"`
	CreatedBy  string    `json:"created_by"`
	Revoked    bool      `json:"revoked"`
	CreatedAt  time.Time `json:"created_at"`
	// Note is an optional message the owner attaches to the link; it is shown
	// on the public landing page.
	Note string `json:"note"`
	// PreviewDocIDs is the owner-curated subset of documents to feature as
	// preview thumbnails. Empty means "fall back to the most recent documents".
	PreviewDocIDs []string `json:"preview_doc_ids"`
	// ExpiresAt is the moment the link stops working. A nil value means the
	// link never expires — an explicit opt-in the owner chooses at creation.
	// Links default to a 24-hour lifetime, set by the API layer.
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
}

// IsExpired reports whether the link has passed its expiry. A link with no
// expiry (ExpiresAt == nil) never expires.
func (sl *ShareLink) IsExpired() bool {
	return sl.ExpiresAt != nil && time.Now().After(*sl.ExpiresAt)
}

// IsLive reports whether the link can still be used: not revoked and not
// expired.
func (sl *ShareLink) IsLive() bool {
	return !sl.Revoked && !sl.IsExpired()
}

// Collaborator holds display-friendly member info for API responses.
type Collaborator struct {
	UserID     string    `json:"user_id"`
	Name       string    `json:"name"`
	AvatarURL  string    `json:"avatar_url"`
	Permission string    `json:"permission"`
	JoinedAt   time.Time `json:"joined_at"`
}

// CreateShareLink inserts a new share link with the given pre-generated token.
// note and previewDocIDs customize the public landing page; both may be empty.
// expiresAt sets when the link stops working; pass nil for a link that never
// expires.
func CreateShareLink(collectionID, createdBy, permission, token, note string, previewDocIDs []string, expiresAt *time.Time) (*ShareLink, error) {
	if previewDocIDs == nil {
		previewDocIDs = []string{}
	}
	idsJSON, err := json.Marshal(previewDocIDs)
	if err != nil {
		return nil, err
	}
	var sl ShareLink
	var idsRaw []byte
	var expRaw sql.NullTime
	// Only the token's hash is stored (see link_tokens.go): the link is shown
	// once, in this response, and never again.
	err = DB.QueryRow(`
		INSERT INTO collection_share_links (collection_id, token_hash, permission, created_by, note, preview_doc_ids, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING `+shareLinkColumns+`
	`, collectionID, HashLinkToken(token), permission, createdBy, note, idsJSON, expiresAt).Scan(
		&sl.ID, &sl.CollectionID, &sl.Permission, &sl.CreatedBy, &sl.Revoked, &sl.CreatedAt, &sl.Note, &idsRaw, &expRaw,
	)
	if err != nil {
		return nil, err
	}
	sl.Token = token
	sl.PreviewDocIDs = decodePreviewDocIDs(idsRaw)
	sl.ExpiresAt = nullTimePtr(expRaw)
	return &sl, nil
}

// nullTimePtr converts a scanned nullable timestamp into a *time.Time, using
// nil for SQL NULL so a "never expires" link round-trips as nil.
func nullTimePtr(t sql.NullTime) *time.Time {
	if !t.Valid {
		return nil
	}
	v := t.Time
	return &v
}

// decodePreviewDocIDs parses the JSONB preview_doc_ids column, always returning
// a non-nil slice so JSON responses render [] rather than null.
func decodePreviewDocIDs(raw []byte) []string {
	ids := []string{}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &ids)
	}
	return ids
}

// shareLinkColumns are a share link's columns in ShareLink's order, without
// the token, which is not stored.
const shareLinkColumns = `id, collection_id, permission, created_by, revoked, created_at, note, preview_doc_ids, expires_at`

// shareLinkByToken matches a row by its token's hash, or, for a row from
// before hashing that SealLegacyLinkTokens has not converted yet, by the
// plaintext. $1 is the hash, $2 the token.
const shareLinkByToken = `(token_hash = $1 OR (token_hash IS NULL AND token = $2))`

// GetShareLinkByToken fetches a share link by its token.
func GetShareLinkByToken(token string) (*ShareLink, error) {
	if token == "" {
		return nil, nil
	}
	var sl ShareLink
	var idsRaw []byte
	var expRaw sql.NullTime
	err := DB.QueryRow(`
		SELECT `+shareLinkColumns+`
		FROM collection_share_links WHERE `+shareLinkByToken+`
	`, HashLinkToken(token), token).Scan(
		&sl.ID, &sl.CollectionID, &sl.Permission, &sl.CreatedBy, &sl.Revoked, &sl.CreatedAt, &sl.Note, &idsRaw, &expRaw,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	sl.Token = token
	sl.PreviewDocIDs = decodePreviewDocIDs(idsRaw)
	sl.ExpiresAt = nullTimePtr(expRaw)
	return &sl, nil
}

// LiveShareTokenCreator returns the login of the user who created a live
// (non-revoked, non-expired) share link, or "" when the token is missing,
// revoked or expired.
//
// A collection share link doubles as a platform invitation: following one can
// auto-approve the new user's signup. The caller decides whether the creator's
// role warrants that (only links shared by an admin do), so this returns the
// creator rather than a bare boolean. Revoking or expiring the link closes the
// auto-approval path.
func LiveShareTokenCreator(token string) string {
	if token == "" {
		return ""
	}
	var createdBy string
	var revoked bool
	var expRaw sql.NullTime
	err := DB.QueryRow(`SELECT created_by, revoked, expires_at FROM collection_share_links WHERE `+shareLinkByToken, HashLinkToken(token), token).Scan(&createdBy, &revoked, &expRaw)
	if err != nil {
		return ""
	}
	if revoked {
		return ""
	}
	if exp := nullTimePtr(expRaw); exp != nil && time.Now().After(*exp) {
		return ""
	}
	return createdBy
}

// RevokeShareLink marks a share link as revoked. Only the collection owner should call this.
func RevokeShareLink(id, ownerID string) error {
	res, err := DB.Exec(`
		UPDATE collection_share_links SET revoked = TRUE
		WHERE id = $1 AND created_by = $2
	`, id, ownerID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// ListShareLinksByCollection returns all share links for a collection.
func ListShareLinksByCollection(collectionID string) ([]ShareLink, error) {
	rows, err := DB.Query(`
		SELECT `+shareLinkColumns+`
		FROM collection_share_links
		WHERE collection_id = $1
		ORDER BY created_at DESC
	`, collectionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ShareLink
	for rows.Next() {
		var sl ShareLink
		var idsRaw []byte
		var expRaw sql.NullTime
		if err := rows.Scan(&sl.ID, &sl.CollectionID, &sl.Permission, &sl.CreatedBy, &sl.Revoked, &sl.CreatedAt, &sl.Note, &idsRaw, &expRaw); err != nil {
			return nil, err
		}
		sl.PreviewDocIDs = decodePreviewDocIDs(idsRaw)
		sl.ExpiresAt = nullTimePtr(expRaw)
		out = append(out, sl)
	}
	return out, rows.Err()
}

// AddCollectionMember upserts a membership row. If the user is already a
// member with lower permission, the permission is upgraded.
func AddCollectionMember(collectionID, userID, permission, shareLinkID string) error {
	_, err := DB.Exec(`
		INSERT INTO collection_members (collection_id, user_id, permission, share_link_id)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (collection_id, user_id) DO UPDATE
		SET permission = CASE
			WHEN EXCLUDED.permission = 'write' THEN 'write'
			ELSE collection_members.permission
		END,
		share_link_id = COALESCE(EXCLUDED.share_link_id, collection_members.share_link_id)
	`, collectionID, userID, permission, shareLinkID)
	return err
}

// RemoveCollectionMemberByOwner removes a member at the owner's request and
// records the removal, so a share link made before it no longer admits them
// (RemovedSince). A member who leaves on their own uses RemoveCollectionMember.
func RemoveCollectionMemberByOwner(collectionID, userID string) error {
	tx, err := DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`DELETE FROM collection_members WHERE collection_id = $1 AND user_id = $2`, collectionID, userID); err != nil {
		return err
	}
	if _, err := tx.Exec(`
		INSERT INTO collection_member_removals (collection_id, user_id, removed_at)
		VALUES ($1, $2, NOW())
		ON CONFLICT (collection_id, user_id) DO UPDATE SET removed_at = NOW()
	`, collectionID, userID); err != nil {
		return err
	}
	return tx.Commit()
}

// RemovedSince reports whether the owner removed userID from the collection
// at or after t, the creation time of the share link they present.
func RemovedSince(collectionID, userID string, t time.Time) (bool, error) {
	var removed bool
	err := DB.QueryRow(`
		SELECT EXISTS (SELECT 1 FROM collection_member_removals
		               WHERE collection_id = $1 AND user_id = $2 AND removed_at >= $3)
	`, collectionID, userID, t).Scan(&removed)
	return removed, err
}

// RemoveCollectionMember removes a user from a collection.
func RemoveCollectionMember(collectionID, userID string) error {
	_, err := DB.Exec(`
		DELETE FROM collection_members
		WHERE collection_id = $1 AND user_id = $2
	`, collectionID, userID)
	return err
}

// ListCollectionMembers returns all members of a collection with display info.
func ListCollectionMembers(collectionID string) ([]Collaborator, error) {
	rows, err := DB.Query(`
		SELECT cm.user_id, COALESCE(NULLIF(u.username, ''), cm.user_id), '', cm.permission, cm.joined_at
		FROM collection_members cm
		LEFT JOIN users u ON u.user_id = cm.user_id
		WHERE cm.collection_id = $1
		ORDER BY cm.joined_at ASC
	`, collectionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Collaborator
	for rows.Next() {
		var c Collaborator
		if err := rows.Scan(&c.UserID, &c.Name, &c.AvatarURL, &c.Permission, &c.JoinedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// CountCollectionMembers returns how many people each of the given
// collections is shared with, in one query. Collections with no members are
// absent from the map (a zero count). The collections list uses this instead
// of one ListCollectionMembers round trip per collection.
func CountCollectionMembers(collectionIDs []string) (map[string]int, error) {
	out := make(map[string]int)
	if len(collectionIDs) == 0 {
		return out, nil
	}
	rows, err := DB.Query(`
		SELECT collection_id::text, COUNT(*)
		FROM collection_members
		WHERE collection_id::text = ANY($1)
		GROUP BY collection_id
	`, pq.Array(collectionIDs))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		out[id] = n
	}
	return out, rows.Err()
}
