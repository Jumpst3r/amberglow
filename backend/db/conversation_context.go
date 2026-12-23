package db

import (
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/google/uuid"
	"github.com/lib/pq"
)

// ConversationThreadRoot returns the id of the first turn of the thread that
// id belongs to: id itself for a first turn, its parent for a follow-up. Only
// rows of email are read, so an id that is not a conversation of email's, or
// not an id at all, yields "" and no error.
func ConversationThreadRoot(id, email string) (string, error) {
	if _, err := uuid.Parse(id); err != nil {
		return "", nil
	}
	var root string
	err := DB.QueryRow(`
		SELECT COALESCE(parent_conversation_id, id)::text
		FROM conversations WHERE id = $1 AND user_email = $2
	`, id, email).Scan(&root)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return root, nil
}

// ListConversationThread returns the most recent turns of the conversation
// thread that id belongs to, oldest first, at most limit of them. A thread is
// a root conversation and every follow-up saved with it as parent; id may
// name the root or any follow-up. Only rows of email are read, so a parent id
// from another account yields nothing.
func ListConversationThread(id, email string, limit int) ([]Conversation, error) {
	if limit <= 0 {
		return nil, nil
	}
	rows, err := DB.Query(`
		WITH root AS (
			SELECT COALESCE(parent_conversation_id, id) AS id
			FROM conversations WHERE id = $1 AND user_email = $2
		)
		SELECT c.id, c.query, COALESCE(c.answer, ''), COALESCE(c.structured_answer, ''), c.sources, COALESCE(c.error, ''), c.created_at, c.about
		FROM conversations c, root
		WHERE c.user_email = $2 AND (c.id = root.id OR c.parent_conversation_id = root.id)
		  AND COALESCE(c.error, '') = ''
		ORDER BY c.created_at DESC
		LIMIT $3
	`, id, email, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Conversation
	for rows.Next() {
		var c Conversation
		var about []byte
		if err := rows.Scan(&c.ID, &c.Query, &c.Answer, &c.StructuredAnswer, &c.Sources, &c.Error, &c.CreatedAt, &about); err != nil {
			return nil, err
		}
		if len(about) > 0 {
			c.About = about
		}
		c.UserEmail = email
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, nil
}

// maxMetadataMatches bounds how many papers a metadata filter may name. The
// ids go into a retrieval filter; a filter that matches this many papers no
// longer narrows anything worth narrowing.
const maxMetadataMatches = 500

// FilterDocumentsByMetadata returns the ids of userID's papers that match
// every given constraint: an author list naming at least one of authors (as a
// whole word, case-insensitive), and a publication year within
// [yearFrom, yearTo] (0 leaves that bound open). Papers without a recorded
// year never match a year constraint. With no constraint at all it returns
// nil without querying. truncated is set when more than maxMetadataMatches
// papers matched and only that many were returned.
func FilterDocumentsByMetadata(userID string, authors []string, yearFrom, yearTo int) (ids []string, truncated bool, err error) {
	patterns := make([]string, 0, len(authors))
	for _, a := range authors {
		a = strings.TrimSpace(a)
		if len([]rune(a)) < 2 {
			continue
		}
		// \m and \M are Postgres word boundaries; QuoteMeta's escapes are
		// valid in its advanced regular expressions.
		patterns = append(patterns, `\m`+regexp.QuoteMeta(a)+`\M`)
	}
	if len(patterns) == 0 && yearFrom <= 0 && yearTo <= 0 {
		return nil, false, nil
	}
	var authorArg interface{}
	if len(patterns) > 0 {
		authorArg = pq.Array(patterns)
	}
	rows, err := DB.Query(`
		SELECT id FROM documents
		WHERE user_id = $1 AND deleted_at IS NULL
		  AND ($2::text[] IS NULL OR EXISTS (
		        SELECT 1 FROM unnest($2::text[]) AS p(pattern)
		        WHERE COALESCE(authors, '') ~* p.pattern))
		  AND ($3::int <= 0 OR (CASE WHEN COALESCE(pub_year, '') ~ '^[0-9]{4}' THEN left(pub_year, 4)::int END) >= $3::int)
		  AND ($4::int <= 0 OR (CASE WHEN COALESCE(pub_year, '') ~ '^[0-9]{4}' THEN left(pub_year, 4)::int END) <= $4::int)
		ORDER BY created_at DESC
		LIMIT $5
	`, userID, authorArg, yearFrom, yearTo, maxMetadataMatches+1)
	if err != nil {
		return nil, false, fmt.Errorf("filter documents by metadata: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, false, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	if len(ids) > maxMetadataMatches {
		return ids[:maxMetadataMatches], true, nil
	}
	return ids, false, nil
}

// LiveDocumentIDs returns which of ids are userID's papers and not in the
// trash. A follow-up that reuses an earlier answer's passages checks them
// against it, so a paper deleted since is not answered from.
func LiveDocumentIDs(userID string, ids []string) (map[string]bool, error) {
	live := make(map[string]bool, len(ids))
	if len(ids) == 0 {
		return live, nil
	}
	rows, err := DB.Query(`
		SELECT id FROM documents
		WHERE user_id = $1 AND deleted_at IS NULL AND id::text = ANY($2)
	`, userID, pq.Array(ids))
	if err != nil {
		return nil, fmt.Errorf("live document ids: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		live[id] = true
	}
	return live, rows.Err()
}

// DocumentIDsInCollections returns which of ids are filed, and not in the
// trash, in any of collectionIDs: through the document_collections index or
// the paper's primary collection. A follow-up that reuses an earlier answer's
// passages checks them against the current question's collection scope with
// it, so a scope narrowed since is not answered around.
func DocumentIDsInCollections(ids, collectionIDs []string) (map[string]bool, error) {
	in := make(map[string]bool, len(ids))
	if len(ids) == 0 || len(collectionIDs) == 0 {
		return in, nil
	}
	rows, err := DB.Query(`
		SELECT d.id::text FROM documents d
		WHERE d.id::text = ANY($1) AND d.deleted_at IS NULL
		  AND (d.collection_id::text = ANY($2)
		       OR EXISTS (SELECT 1 FROM document_collections dc
		                  WHERE dc.document_id = d.id AND dc.collection_id::text = ANY($2)))
	`, pq.Array(ids), pq.Array(collectionIDs))
	if err != nil {
		return nil, fmt.Errorf("documents in collections: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		in[id] = true
	}
	return in, rows.Err()
}
