package db

import (
	"database/sql"
	"errors"
	"strings"
	"time"
)

// ExtensionTokenIdleTimeout invalidates a token that has gone unused for this
// long, independently of its expiry: a key pasted into a browser that was then
// wiped or handed on should not stay live for the rest of its 90 days.
const ExtensionTokenIdleTimeout = 60 * 24 * time.Hour

type ExtensionToken struct {
	ID         string     `json:"id"`
	UserID     string     `json:"user_id"`
	Name       string     `json:"name"`
	Scopes     []string   `json:"scopes"`
	CreatedAt  time.Time  `json:"created_at"`
	ExpiresAt  time.Time  `json:"expires_at"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
}

// ExtensionTokenAuth is what a successful bearer lookup resolves to: the owning
// user plus the scopes that token may exercise.
type ExtensionTokenAuth struct {
	ID     string
	UserID string
	// Status is the owner's approval status, read from the same row the token
	// was resolved against so no caller has to guess it on a lookup error.
	Status string
	Scopes []string
}

func InsertExtensionToken(id, userID, tokenHash, name string, scopes []string, expiresAt time.Time, tokenVersion int) error {
	_, err := DB.Exec(`
		INSERT INTO extension_tokens (id, user_id, token_hash, name, scopes, created_at, expires_at, token_version)
		VALUES ($1, $2, $3, $4, $5, now(), $6, $7)
	`, id, userID, tokenHash, name, encodeScopes(scopes), expiresAt, tokenVersion)
	return err
}

func ListExtensionTokens(userID string) ([]ExtensionToken, error) {
	rows, err := DB.Query(`
		SELECT id, user_id, name, scopes, created_at, expires_at, last_used_at
		FROM extension_tokens
		WHERE user_id = $1
		ORDER BY created_at DESC
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []ExtensionToken
	for rows.Next() {
		var t ExtensionToken
		var scopes string
		if err := rows.Scan(&t.ID, &t.UserID, &t.Name, &scopes, &t.CreatedAt, &t.ExpiresAt, &t.LastUsedAt); err != nil {
			return nil, err
		}
		t.Scopes = decodeScopes(scopes)
		out = append(out, t)
	}
	return out, rows.Err()
}

// ErrExtensionTokenNotFound is DeleteExtensionToken's answer for an id the
// user holds no token under.
var ErrExtensionTokenNotFound = errors.New("token not found")

func DeleteExtensionToken(id, userID string) error {
	res, err := DB.Exec(`DELETE FROM extension_tokens WHERE id = $1 AND user_id = $2`, id, userID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrExtensionTokenNotFound
	}
	return nil
}

// DeleteExtensionTokensForUser removes every extension token the user holds and
// returns how many were dropped. "Revoke every token" bumps the JWT generation,
// which says nothing about a credential class that carries no claims — so that
// class is deleted outright rather than versioned into a stale row the owner
// still sees listed as active.
func DeleteExtensionTokensForUser(userID string) (int64, error) {
	res, err := DB.Exec(`DELETE FROM extension_tokens WHERE user_id = $1`, userID)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// LookupExtensionToken resolves a token hash to its owner, approval status and
// scopes, or (nil, sql.ErrNoRows) if the token is unknown, expired, idle past
// the timeout, was issued before the owner's last "revoke every token", or
// names a user who no longer exists (the join fails closed). last_used_at is
// refreshed on a hit.
func LookupExtensionToken(tokenHash string) (*ExtensionTokenAuth, error) {
	var auth ExtensionTokenAuth
	var scopes string
	err := DB.QueryRow(`
		SELECT t.id, t.user_id, u.status, t.scopes
		FROM extension_tokens t
		JOIN users u ON u.user_id = t.user_id
		WHERE t.token_hash = $1
		  AND t.expires_at > now()
		  AND COALESCE(t.last_used_at, t.created_at) > now() - make_interval(hours => $2)
		  AND t.token_version = u.token_version
	`, tokenHash, int(ExtensionTokenIdleTimeout.Hours())).Scan(&auth.ID, &auth.UserID, &auth.Status, &scopes)
	if err != nil {
		return nil, err
	}
	auth.Scopes = decodeScopes(scopes)
	_, _ = DB.Exec(`UPDATE extension_tokens SET last_used_at = now() WHERE id = $1`, auth.ID)
	return &auth, nil
}

// LookupExtensionTokenIfExists is the same as LookupExtensionToken but returns
// (nil, nil) for a token that does not resolve instead of sql.ErrNoRows.
func LookupExtensionTokenIfExists(tokenHash string) (*ExtensionTokenAuth, error) {
	auth, err := LookupExtensionToken(tokenHash)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return auth, err
}

func encodeScopes(scopes []string) string {
	return strings.Join(scopes, ",")
}

func decodeScopes(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
