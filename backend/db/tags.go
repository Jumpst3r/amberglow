package db

import (
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/lib/pq"
)

// Tag represents a user-defined label that can be applied to documents.
type Tag struct {
	ID        string    `json:"id"`
	UserID    string    `json:"user_id"`
	Name      string    `json:"name"`
	Color     string    `json:"color"`
	CreatedAt time.Time `json:"created_at"`
}

// GetOrCreateTag returns the existing tag for (userID, name) or inserts a new
// one. An empty color leaves an existing tag's color alone, so a caller that
// only knows the tag's name — the MCP set_tags tool, say — cannot silently
// reset a color the user chose.
//
// Names match case-insensitively: "TEE" and "tee" are one tag, kept under
// whichever spelling was created first. Without this an agent tagging from
// memory splits a label across spellings and the tag filter shows half.
func GetOrCreateTag(userID, name, color string) (*Tag, error) {
	var t Tag
	err := DB.QueryRow(`
		SELECT id, user_id, name, color, created_at FROM tags
		WHERE user_id = $1 AND lower(name) = lower($2)
		ORDER BY created_at, id LIMIT 1
	`, userID, name).Scan(&t.ID, &t.UserID, &t.Name, &t.Color, &t.CreatedAt)
	if err == nil {
		if color != "" && color != t.Color {
			if _, err := DB.Exec(`UPDATE tags SET color = $2 WHERE id = $1`, t.ID, color); err != nil {
				return nil, err
			}
			t.Color = color
		}
		return &t, nil
	}
	if err != sql.ErrNoRows {
		return nil, err
	}
	err = DB.QueryRow(`
		INSERT INTO tags (user_id, name, color)
		VALUES ($1, $2, $3)
		ON CONFLICT (user_id, name) DO UPDATE SET color = COALESCE(NULLIF(EXCLUDED.color, ''), tags.color)
		RETURNING id, user_id, name, color, created_at
	`, userID, name, color).Scan(&t.ID, &t.UserID, &t.Name, &t.Color, &t.CreatedAt)
	return &t, err
}

// GetTagByName returns the user's tag with that name, matched
// case-insensitively, or (nil, nil) when there is none.
func GetTagByName(userID, name string) (*Tag, error) {
	var t Tag
	err := DB.QueryRow(`
		SELECT id, user_id, name, color, created_at FROM tags
		WHERE user_id = $1 AND lower(name) = lower($2)
		ORDER BY created_at, id LIMIT 1
	`, userID, name).Scan(&t.ID, &t.UserID, &t.Name, &t.Color, &t.CreatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// TagUsage is a tag with how many live (untrashed) documents carry it.
type TagUsage struct {
	Tag
	DocumentCount int `json:"document_count"`
}

// ListTagUsage returns every tag the user owns with its live document count,
// ordered by name. Unused tags are included, at zero, so they can be found and
// deleted.
func ListTagUsage(userID string) ([]TagUsage, error) {
	rows, err := DB.Query(`
		SELECT t.id, t.user_id, t.name, t.color, t.created_at,
		       COUNT(d.id) AS n
		FROM tags t
		LEFT JOIN document_tags dt ON dt.tag_id = t.id
		LEFT JOIN documents d ON d.id = dt.document_id AND d.deleted_at IS NULL
		WHERE t.user_id = $1
		GROUP BY t.id
		ORDER BY lower(t.name), t.created_at
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TagUsage
	for rows.Next() {
		var u TagUsage
		if err := rows.Scan(&u.ID, &u.UserID, &u.Name, &u.Color, &u.CreatedAt, &u.DocumentCount); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// RenameTag gives one of the user's tags a new name. When another tag of
// theirs already has that name (case-insensitively), the two are merged: the
// renamed tag's documents move onto the existing one and the renamed tag is
// deleted. It returns the tag that carries the name afterwards and whether a
// merge happened.
func RenameTag(userID, tagID, newName string) (*Tag, bool, error) {
	tx, err := DB.Begin()
	if err != nil {
		return nil, false, err
	}
	defer tx.Rollback() //nolint:errcheck // no-op once committed

	var target Tag
	err = tx.QueryRow(`
		SELECT id, user_id, name, color, created_at FROM tags
		WHERE user_id = $1 AND lower(name) = lower($2) AND id::text <> $3
		ORDER BY created_at, id LIMIT 1
	`, userID, newName, tagID).Scan(&target.ID, &target.UserID, &target.Name, &target.Color, &target.CreatedAt)
	switch {
	case err == sql.ErrNoRows:
		var t Tag
		if err := tx.QueryRow(`
			UPDATE tags SET name = $3 WHERE id::text = $1 AND user_id = $2
			RETURNING id, user_id, name, color, created_at
		`, tagID, userID, newName).Scan(&t.ID, &t.UserID, &t.Name, &t.Color, &t.CreatedAt); err != nil {
			return nil, false, err
		}
		return &t, false, tx.Commit()
	case err != nil:
		return nil, false, err
	}

	if _, err := tx.Exec(`
		INSERT INTO document_tags (document_id, tag_id)
		SELECT document_id, $2::uuid FROM document_tags WHERE tag_id::text = $1
		ON CONFLICT DO NOTHING
	`, tagID, target.ID); err != nil {
		return nil, false, err
	}
	if _, err := tx.Exec(`DELETE FROM tags WHERE id::text = $1 AND user_id = $2`, tagID, userID); err != nil {
		return nil, false, err
	}
	return &target, true, tx.Commit()
}

// GetTagByID returns the user's tag with that id, or (nil, nil) when the user
// has no such tag.
func GetTagByID(userID, tagID string) (*Tag, error) {
	var t Tag
	err := DB.QueryRow(`SELECT id, user_id, name, color, created_at FROM tags WHERE id::text = $1 AND user_id = $2`,
		tagID, userID).Scan(&t.ID, &t.UserID, &t.Name, &t.Color, &t.CreatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// ListTagsByUserID returns all tags owned by a user, ordered by name.
func ListTagsByUserID(userID string) ([]Tag, error) {
	rows, err := DB.Query(`SELECT id, user_id, name, color, created_at FROM tags WHERE user_id = $1 ORDER BY name`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var tags []Tag
	for rows.Next() {
		var t Tag
		if err := rows.Scan(&t.ID, &t.UserID, &t.Name, &t.Color, &t.CreatedAt); err != nil {
			return nil, err
		}
		tags = append(tags, t)
	}
	return tags, rows.Err()
}

// ListTagsForDocument returns the tags viewer assigned to a document.
//
// Tags are private: only viewer's own are listed. A paper is tagged by its
// owner alone, so a collaborator reading a shared paper sees none of them.
func ListTagsForDocument(viewer, docID string) ([]Tag, error) {
	rows, err := DB.Query(`
		SELECT t.id, t.user_id, t.name, t.color, t.created_at
		FROM tags t
		JOIN document_tags dt ON dt.tag_id = t.id
		WHERE dt.document_id = $1 AND t.user_id = $2
		ORDER BY t.name
	`, docID, viewer)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var tags []Tag
	for rows.Next() {
		var t Tag
		if err := rows.Scan(&t.ID, &t.UserID, &t.Name, &t.Color, &t.CreatedAt); err != nil {
			return nil, err
		}
		tags = append(tags, t)
	}
	return tags, rows.Err()
}

// SetDocumentTags replaces all tags for a document with the given tag IDs.
func SetDocumentTags(docID string, tagIDs []string) error {
	tx, err := DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.Exec(`DELETE FROM document_tags WHERE document_id = $1`, docID); err != nil {
		return err
	}
	for _, tagID := range tagIDs {
		if _, err := tx.Exec(`INSERT INTO document_tags (document_id, tag_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`, docID, tagID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// DeleteTag removes a tag by ID, scoped to the given user.
func DeleteTag(userID, tagID string) error {
	_, err := DB.Exec(`DELETE FROM tags WHERE id = $1 AND user_id = $2`, tagID, userID)
	return err
}

// ListTagsForDocuments returns a map of docID -> []Tag for a batch of documents.
//
// The ids go in as one array parameter rather than one $n placeholder each,
// which would give every library size its own query text and fail past
// Postgres's 65,535-parameter limit.
//
// Only viewer's own tags are listed, as for ListTagsForDocument.
func ListTagsForDocuments(viewer string, docIDs []string) (map[string][]Tag, error) {
	if len(docIDs) == 0 {
		return nil, nil
	}
	rows, err := DB.Query(`
		SELECT dt.document_id, t.id, t.user_id, t.name, t.color, t.created_at
		FROM document_tags dt
		JOIN tags t ON t.id = dt.tag_id
		WHERE dt.document_id = ANY($1) AND t.user_id = $2
		ORDER BY t.name
	`, pq.Array(docIDs), viewer)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make(map[string][]Tag)
	for rows.Next() {
		var docID string
		var t Tag
		if err := rows.Scan(&docID, &t.ID, &t.UserID, &t.Name, &t.Color, &t.CreatedAt); err != nil {
			return nil, err
		}
		result[docID] = append(result[docID], t)
	}
	return result, rows.Err()
}

// CountTagOwnedByUser returns how many of the given tag IDs belong to the user.
func CountTagOwnedByUser(userID string, tagIDs []string) (int, error) {
	if len(tagIDs) == 0 {
		return 0, nil
	}
	placeholders := make([]string, len(tagIDs))
	args := make([]interface{}, len(tagIDs)+1)
	args[0] = userID
	for i, id := range tagIDs {
		placeholders[i] = fmt.Sprintf("$%d", i+2)
		args[i+1] = id
	}
	query := fmt.Sprintf(`SELECT COUNT(*) FROM tags WHERE user_id = $1 AND id IN (%s)`, strings.Join(placeholders, ","))
	var count int
	err := DB.QueryRow(query, args...).Scan(&count)
	return count, err
}

// UpdateTagsForDocuments adds and removes tags across many documents at once,
// leaving each document's other tags alone. Only the user's own documents and
// the user's own tags are touched; anything else in the lists is skipped.
// Returns how many of the documents qualified.
func UpdateTagsForDocuments(userID string, docIDs, add, remove []string) (int, error) {
	if len(docIDs) == 0 {
		return 0, nil
	}
	tx, err := DB.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	var owned []string
	rows, err := tx.Query(`SELECT id::text FROM documents
		WHERE user_id = $1 AND deleted_at IS NULL AND id::text = ANY($2)`, userID, pq.Array(docIDs))
	if err != nil {
		return 0, err
	}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, err
		}
		owned = append(owned, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	if len(owned) == 0 {
		return 0, nil
	}

	if len(remove) > 0 {
		if _, err := tx.Exec(`DELETE FROM document_tags
			WHERE document_id::text = ANY($1)
			  AND tag_id IN (SELECT id FROM tags WHERE user_id = $2 AND id::text = ANY($3))`,
			pq.Array(owned), userID, pq.Array(remove)); err != nil {
			return 0, err
		}
	}
	if len(add) > 0 {
		if _, err := tx.Exec(`INSERT INTO document_tags (document_id, tag_id)
			SELECT d.id, t.id
			FROM documents d CROSS JOIN tags t
			WHERE d.id::text = ANY($1) AND t.user_id = $2 AND t.id::text = ANY($3)
			ON CONFLICT DO NOTHING`,
			pq.Array(owned), userID, pq.Array(add)); err != nil {
			return 0, err
		}
	}
	return len(owned), tx.Commit()
}
