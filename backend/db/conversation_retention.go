package db

import "database/sql"

// oldConversationThreads selects, as root, the threads of account $1 that
// auto-delete removes: no question asked in them for three months, and no live
// public link to any of their turns. A thread goes as a whole, so a recent
// follow-up keeps the question it follows. Follow-ups whose first turn is
// already gone count as a thread of their own.
const oldConversationThreads = `
	SELECT COALESCE(c.parent_conversation_id, c.id) AS root
	FROM conversations c
	WHERE c.user_email = $1
	GROUP BY 1
	HAVING MAX(c.created_at) < NOW() - INTERVAL '3 months'
	   AND NOT BOOL_OR(EXISTS (
	         SELECT 1 FROM conversation_share_links l
	         WHERE l.conversation_id = c.id AND NOT l.revoked
	           AND (l.expires_at IS NULL OR l.expires_at > NOW())))`

// GetAutoDeleteConversations reports whether the account has its old
// conversations deleted. An account that never chose keeps them.
func GetAutoDeleteConversations(userID string) (bool, error) {
	var on bool
	err := DB.QueryRow(`SELECT auto_delete_conversations FROM user_preferences WHERE user_id = $1`, userID).Scan(&on)
	if err == sql.ErrNoRows {
		return false, nil
	}
	return on, err
}

// SetAutoDeleteConversations records the account's choice.
func SetAutoDeleteConversations(userID string, on bool) error {
	_, err := DB.Exec(`
		INSERT INTO user_preferences (user_id, auto_delete_conversations)
		VALUES ($1, $2)
		ON CONFLICT (user_id) DO UPDATE SET auto_delete_conversations = EXCLUDED.auto_delete_conversations
	`, userID, on)
	return err
}

// ListAutoDeleteAccounts returns the accounts that have auto-delete on.
func ListAutoDeleteAccounts() ([]string, error) {
	rows, err := DB.Query(`SELECT user_id FROM user_preferences WHERE auto_delete_conversations`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// CountOldConversations returns how many conversations of the account's list
// PurgeOldConversations would delete now, whether or not auto-delete is on.
func CountOldConversations(userID string) (int, error) {
	var n int
	err := DB.QueryRow(`
		SELECT COUNT(*) FROM conversations
		WHERE user_email = $1 AND parent_conversation_id IS NULL
		  AND id IN (`+oldConversationThreads+`)
	`, userID).Scan(&n)
	return n, err
}

// PurgeOldConversations deletes the account's old, unshared threads and returns
// how many conversations of its list went. It deletes nothing unless
// auto-delete is on when it runs, so a sweep never outruns a reader who has
// just turned it off.
func PurgeOldConversations(userID string) (int, error) {
	var n int
	err := DB.QueryRow(`
		WITH gone AS (
			DELETE FROM conversations
			WHERE user_email = $1
			  AND COALESCE(parent_conversation_id, id) IN (`+oldConversationThreads+`)
			  AND EXISTS (SELECT 1 FROM user_preferences
			              WHERE user_id = $1 AND auto_delete_conversations)
			RETURNING parent_conversation_id
		)
		SELECT COUNT(*) FROM gone WHERE parent_conversation_id IS NULL
	`, userID).Scan(&n)
	return n, err
}
