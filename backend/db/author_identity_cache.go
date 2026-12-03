package db

import (
	"database/sql"
	"errors"
	"strings"
	"time"
)

// AuthorIdentity is a cached answer to "who is this name on this paper": an
// OpenAlex author profile, or the record that there was none (AuthorID "").
type AuthorIdentity struct {
	AuthorID    string
	Name        string
	ORCID       string
	Affiliation string
	ResolvedAt  time.Time
}

// How long a cached answer stands. A found profile changes rarely; a miss is
// retried sooner, since OpenAlex indexes papers late.
const (
	authorIdentityTTL     = 30 * 24 * time.Hour
	authorIdentityMissTTL = 7 * 24 * time.Hour
)

// GetAuthorIdentity returns the cached identity for a name on a DOI, or nil
// when nothing fresh is cached.
func GetAuthorIdentity(doi, nameKey string) (*AuthorIdentity, error) {
	var a AuthorIdentity
	err := DB.QueryRow(`
		SELECT author_id, display_name, orcid, affiliation, resolved_at
		FROM author_identity_cache
		WHERE doi = $1 AND name_key = $2`,
		strings.ToLower(doi), nameKey,
	).Scan(&a.AuthorID, &a.Name, &a.ORCID, &a.Affiliation, &a.ResolvedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	ttl := authorIdentityTTL
	if a.AuthorID == "" {
		ttl = authorIdentityMissTTL
	}
	if time.Since(a.ResolvedAt) > ttl {
		return nil, nil
	}
	return &a, nil
}

// PutAuthorIdentity caches a lookup's answer. A nil identity records a miss.
func PutAuthorIdentity(doi, nameKey string, a *AuthorIdentity) error {
	if a == nil {
		a = &AuthorIdentity{}
	}
	_, err := DB.Exec(`
		INSERT INTO author_identity_cache (doi, name_key, author_id, display_name, orcid, affiliation, resolved_at)
		VALUES ($1, $2, $3, $4, $5, $6, NOW())
		ON CONFLICT (doi, name_key) DO UPDATE SET
			author_id = EXCLUDED.author_id, display_name = EXCLUDED.display_name,
			orcid = EXCLUDED.orcid, affiliation = EXCLUDED.affiliation,
			resolved_at = EXCLUDED.resolved_at`,
		strings.ToLower(doi), nameKey, a.AuthorID, a.Name, a.ORCID, a.Affiliation)
	return err
}
