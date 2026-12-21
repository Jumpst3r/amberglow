package db

import (
	"database/sql"
	"errors"
	"time"
)

// BibFeed is a secret URL serving a bibliography without a session. The token
// is looked up by its hash, and kept sealed besides (see link_tokens.go), so
// the owner can copy the link again into a second Overleaf project:
// re-issuing it on every copy would break every project using it.
type BibFeed struct {
	ID     string `json:"id"`
	UserID string `json:"-"`
	// CollectionID is set for a feed of one collection, TagID for a feed of
	// one tag's papers; both are empty for a feed of the whole library.
	CollectionID string     `json:"collection_id"`
	TagID        string     `json:"tag_id,omitempty"`
	Token        string     `json:"-"`
	CreatedAt    time.Time  `json:"created_at"`
	LastUsedAt   *time.Time `json:"last_used_at,omitempty"`
}

// FeedScope names what a feed covers: a collection, a tag, or — both empty —
// the whole library. At most one of the two is set.
type FeedScope struct {
	CollectionID string
	TagID        string
}

// bibFeedColumns lists a feed's columns in scanBibFeed's order: the sealed
// token and, for a row from before hashing, the plaintext.
const bibFeedColumns = `id, user_id, COALESCE(collection_id::text, ''), COALESCE(tag_id::text, ''), token_sealed, token, created_at, last_used_at`

func scanBibFeed(row interface{ Scan(...any) error }) (*BibFeed, error) {
	var f BibFeed
	var sealed, legacy sql.NullString
	if err := row.Scan(&f.ID, &f.UserID, &f.CollectionID, &f.TagID, &sealed, &legacy, &f.CreatedAt, &f.LastUsedAt); err != nil {
		return nil, err
	}
	f.Token = openLinkToken(linkPurposeBibFeed, sealed, legacy)
	return &f, nil
}

func nullableID(id string) any {
	if id == "" {
		return nil
	}
	return id
}

// scopeMatch is the WHERE fragment selecting a user's feed for one scope;
// $1 is the user, $2 the collection and $3 the tag.
const scopeMatch = `user_id = $1 AND collection_id IS NOT DISTINCT FROM $2::uuid AND tag_id IS NOT DISTINCT FROM $3::uuid`

// GetBibFeed returns the user's feed for a scope, or (nil, nil) when there is
// none.
func GetBibFeed(userID string, scope FeedScope) (*BibFeed, error) {
	f, err := scanBibFeed(DB.QueryRow(`
		SELECT `+bibFeedColumns+`
		FROM bib_feeds
		WHERE `+scopeMatch,
		userID, nullableID(scope.CollectionID), nullableID(scope.TagID)))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return f, err
}

// ReplaceBibFeed issues a feed for the scope, replacing any existing one so
// the old link stops resolving in the same transaction.
func ReplaceBibFeed(id, userID string, scope FeedScope, token string) (*BibFeed, error) {
	tx, err := DB.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() //nolint:errcheck
	if _, err := tx.Exec(`DELETE FROM bib_feeds WHERE `+scopeMatch,
		userID, nullableID(scope.CollectionID), nullableID(scope.TagID)); err != nil {
		return nil, err
	}
	f, err := scanBibFeed(tx.QueryRow(`
		INSERT INTO bib_feeds (id, user_id, collection_id, tag_id, token_hash, token_sealed)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING `+bibFeedColumns,
		id, userID, nullableID(scope.CollectionID), nullableID(scope.TagID), HashLinkToken(token), sealLinkToken(linkPurposeBibFeed, token)))
	if err != nil {
		return nil, err
	}
	f.Token = token
	return f, tx.Commit()
}

// DeleteBibFeed turns off the user's feed for a scope. Deleting one that does
// not exist is not an error: the outcome the caller wants already holds.
func DeleteBibFeed(userID string, scope FeedScope) error {
	_, err := DB.Exec(`DELETE FROM bib_feeds WHERE `+scopeMatch,
		userID, nullableID(scope.CollectionID), nullableID(scope.TagID))
	return err
}

// DeleteBibFeedsForUser removes every feed the user holds, for "revoke every
// token", and returns how many were dropped.
func DeleteBibFeedsForUser(userID string) (int64, error) {
	res, err := DB.Exec(`DELETE FROM bib_feeds WHERE user_id = $1`, userID)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// LookupBibFeed resolves a token to its feed, or (nil, nil) when the token is
// unknown or its owner is not an approved account. last_used_at is refreshed
// on a hit so the owner can see whether a link is still being fetched.
func LookupBibFeed(token string) (*BibFeed, error) {
	if token == "" {
		return nil, nil
	}
	// By hash, or a legacy row not converted yet by its plaintext.
	f, err := scanBibFeed(DB.QueryRow(`
		SELECT f.id, f.user_id, COALESCE(f.collection_id::text, ''), COALESCE(f.tag_id::text, ''), f.token_sealed, f.token, f.created_at, f.last_used_at
		FROM bib_feeds f
		JOIN users u ON u.user_id = f.user_id
		WHERE (f.token_hash = $1 OR (f.token_hash IS NULL AND f.token = $3)) AND u.status = $2
	`, HashLinkToken(token), UserStatusApproved, token))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	_, _ = DB.Exec(`UPDATE bib_feeds SET last_used_at = now() WHERE id = $1`, f.ID)
	f.Token = token
	return f, nil
}
