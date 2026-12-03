package db

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/lib/pq"
)

// IsUniqueViolation reports whether err is Postgres refusing a write that would
// break a unique index — for a citation key, that another paper in the same
// library already has it.
func IsUniqueViolation(err error) bool {
	var pqErr *pq.Error
	return errors.As(err, &pqErr) && pqErr.Code == "23505"
}

// CitationKeysInUse returns every citation key assigned in one owner's library,
// trashed papers included (their keys stay reserved for a restore).
func CitationKeysInUse(ownerID string) (map[string]bool, error) {
	rows, err := DB.Query(`SELECT citation_key FROM documents WHERE user_id = $1 AND citation_key <> ''`, ownerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	keys := map[string]bool{}
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, err
		}
		keys[k] = true
	}
	return keys, rows.Err()
}

// ErrCitationKeyTaken is returned by ClaimCitationKey when another paper in the
// owner's library already holds the key.
var ErrCitationKeyTaken = errors.New("db: citation key already in use")

// ClaimCitationKey assigns key to a document that has none yet, and returns the
// key the document ends up with.
//
// A document that already has a key keeps it, and that key is returned: two
// exports racing to assign one both come back with the same answer. A key held
// by another of the owner's papers returns ErrCitationKeyTaken, and the caller
// tries the next candidate.
func ClaimCitationKey(docID, ownerID, key string) (string, error) {
	if strings.TrimSpace(key) == "" {
		return "", fmt.Errorf("db: empty citation key")
	}
	var stored string
	err := DB.QueryRow(`
		UPDATE documents SET citation_key = $1
		WHERE id = $2 AND user_id = $3 AND citation_key = ''
		RETURNING citation_key`, key, docID, ownerID).Scan(&stored)
	switch {
	case IsUniqueViolation(err):
		return "", ErrCitationKeyTaken
	case errors.Is(err, sql.ErrNoRows):
		// Already assigned (or not this owner's document): report what is there.
		err = DB.QueryRow(`SELECT citation_key FROM documents WHERE id = $1 AND user_id = $2`, docID, ownerID).Scan(&stored)
		if err != nil {
			return "", err
		}
		return stored, nil
	case err != nil:
		return "", err
	}
	return stored, nil
}

// SetDocumentRawCSL caches the upstream CSL-JSON record for a document's DOI.
// It does not touch updated_at: the cache is not an edit to the paper.
func SetDocumentRawCSL(docID, raw string) error {
	_, err := DB.Exec(`UPDATE documents SET raw_csl = $1 WHERE id = $2`, raw, docID)
	return err
}

// fillableColumns are the bibliographic columns FillEmptyDocumentFields may
// write.
var fillableColumns = map[string]bool{
	"venue": true, "venue_type": true, "pub_year": true, "volume": true,
	"number": true, "pages": true, "publisher": true,
}

// FillEmptyDocumentFields writes each value only into a column that is still
// empty, so an upstream record completes a paper's metadata without ever
// overwriting a value a person or an earlier source put there. Unknown fields
// and empty values are ignored.
func FillEmptyDocumentFields(docID string, fields map[string]string) error {
	var sets []string
	var args []any
	for col, v := range fields {
		v = strings.TrimSpace(v)
		if !fillableColumns[col] || v == "" {
			continue
		}
		args = append(args, v)
		sets = append(sets, fmt.Sprintf("%[1]s = CASE WHEN COALESCE(%[1]s, '') = '' THEN $%[2]d ELSE %[1]s END", col, len(args)))
	}
	if len(sets) == 0 {
		return nil
	}
	args = append(args, docID)
	_, err := DB.Exec(fmt.Sprintf(`UPDATE documents SET %s WHERE id = $%d`, strings.Join(sets, ", "), len(args)), args...)
	return err
}
