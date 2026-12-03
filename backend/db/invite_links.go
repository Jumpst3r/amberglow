package db

import (
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"
	"strings"
	"time"
)

// InviteLink is a signup link: anyone who signs in through a live one is
// approved without waiting in the queue. A link stops working when it is
// revoked, expires, or has been used max_uses times.
type InviteLink struct {
	ID         int64      `json:"id"`
	Token      string     `json:"token"`
	Label      string     `json:"label"`
	CreatedAt  time.Time  `json:"created_at"`
	ExpiresAt  *time.Time `json:"expires_at,omitempty"`
	MaxUses    *int       `json:"max_uses,omitempty"`
	UseCount   int        `json:"use_count"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
	RevokedAt  *time.Time `json:"revoked_at,omitempty"`
	// Live is derived: not revoked, not expired, not used up.
	Live bool `json:"live"`
}

const inviteColumns = `id, token, label, created_at, expires_at, max_uses, use_count, last_used_at, revoked_at,
	(revoked_at IS NULL AND (expires_at IS NULL OR expires_at > NOW()) AND (max_uses IS NULL OR use_count < max_uses))`

func scanInvite(row interface{ Scan(...any) error }) (InviteLink, error) {
	var l InviteLink
	err := row.Scan(&l.ID, &l.Token, &l.Label, &l.CreatedAt, &l.ExpiresAt, &l.MaxUses, &l.UseCount, &l.LastUsedAt, &l.RevokedAt, &l.Live)
	return l, err
}

func generateInviteToken() (string, error) {
	b := make([]byte, 18)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// ErrInviteNotFound is returned for an unknown invite id.
var ErrInviteNotFound = errors.New("invite not found")

// ListInviteLinks returns every link, live ones first, newest first.
func ListInviteLinks() ([]InviteLink, error) {
	rows, err := DB.Query(`SELECT ` + inviteColumns + ` FROM invite_links ORDER BY revoked_at IS NOT NULL, created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []InviteLink{}
	for rows.Next() {
		l, err := scanInvite(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// NewInviteLink is what the admin fills in to create a link.
type NewInviteLink struct {
	Label     string     `json:"label"`
	ExpiresAt *time.Time `json:"expires_at"`
	MaxUses   *int       `json:"max_uses"`
}

// CreateInviteLink mints a new link.
func CreateInviteLink(in NewInviteLink) (*InviteLink, error) {
	token, err := generateInviteToken()
	if err != nil {
		return nil, err
	}
	if in.MaxUses != nil && *in.MaxUses <= 0 {
		in.MaxUses = nil
	}
	label := strings.TrimSpace(in.Label)
	if len(label) > 100 {
		label = label[:100]
	}
	l, err := scanInvite(DB.QueryRow(`
		INSERT INTO invite_links (token, label, expires_at, max_uses) VALUES ($1, $2, $3, $4)
		RETURNING `+inviteColumns, token, label, in.ExpiresAt, in.MaxUses))
	if err != nil {
		return nil, err
	}
	return &l, nil
}

// RevokeInviteLink stops a link working. Idempotent.
func RevokeInviteLink(id int64) (*InviteLink, error) {
	l, err := scanInvite(DB.QueryRow(`
		UPDATE invite_links SET revoked_at = COALESCE(revoked_at, NOW()) WHERE id = $1
		RETURNING `+inviteColumns, id))
	if err == sql.ErrNoRows {
		return nil, ErrInviteNotFound
	}
	if err != nil {
		return nil, err
	}
	return &l, nil
}

// LiveInvite returns the live link carrying token, or nil. An empty token, an
// unknown one, and a dead link all return nil.
func LiveInvite(token string) *InviteLink {
	if token == "" {
		return nil
	}
	l, err := scanInvite(DB.QueryRow(`SELECT `+inviteColumns+` FROM invite_links WHERE token = $1`, token))
	if err != nil || !l.Live {
		return nil
	}
	return &l
}

// InviteTokenExists reports whether token names an invite link, live or not.
func InviteTokenExists(token string) bool {
	if token == "" {
		return false
	}
	var exists bool
	if err := DB.QueryRow(`SELECT EXISTS (SELECT 1 FROM invite_links WHERE token = $1)`, token).Scan(&exists); err != nil {
		return false
	}
	return exists
}

// ConsumeInvite counts one approval against a link. The increment is
// conditional on the link still being live, so the last use of a capped link
// cannot be spent twice; it reports whether the use was counted.
func ConsumeInvite(id int64) (bool, error) {
	res, err := DB.Exec(`
		UPDATE invite_links SET use_count = use_count + 1, last_used_at = NOW()
		WHERE id = $1 AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at > NOW())
		  AND (max_uses IS NULL OR use_count < max_uses)
	`, id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}
