package db

import (
	"encoding/json"
	"time"

	"github.com/lib/pq"
)

type Conversation struct {
	ID                   string          `json:"id"`
	UserEmail            string          `json:"user_email"`
	Query                string          `json:"query"`
	RewrittenQuery       string          `json:"rewritten_query,omitempty"`
	Answer               string          `json:"answer,omitempty"`
	StructuredAnswer     string          `json:"structured_answer,omitempty"`
	Sources              json.RawMessage `json:"sources"`
	Error                string          `json:"error,omitempty"`
	Message              string          `json:"message,omitempty"`
	TraceID              string          `json:"trace_id,omitempty"`
	DurationMs           int             `json:"duration_ms"`
	CreatedAt            time.Time       `json:"created_at"`
	ParentConversationID string          `json:"parent_conversation_id,omitempty"`
	// Stats is the answer's "stats for nerds" (conversation.AnswerStats), or
	// nil for conversations saved before it was recorded.
	Stats json.RawMessage `json:"stats,omitempty"`
	// About is what the question was asked about when the reader pointed at
	// it (conversation.About), or nil.
	About json.RawMessage `json:"about,omitempty"`
}

type ConversationSummary struct {
	ID        string    `json:"id"`
	Query     string    `json:"query"`
	Error     string    `json:"error,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

func InsertConversation(c *Conversation) error {
	if c.Sources == nil {
		c.Sources = json.RawMessage("[]")
	}
	var parentID *string
	if c.ParentConversationID != "" {
		parentID = &c.ParentConversationID
	}
	err := DB.QueryRow(`
		INSERT INTO conversations (id, user_email, query, rewritten_query, answer, structured_answer, sources, error, message, trace_id, duration_ms, parent_conversation_id, stats, about)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
		RETURNING created_at
	`, c.ID, c.UserEmail, c.Query, c.RewrittenQuery, c.Answer, c.StructuredAnswer, c.Sources, c.Error, c.Message, c.TraceID, c.DurationMs, parentID, nullableStatsJSON(c.Stats), nullableStatsJSON(c.About),
	).Scan(&c.CreatedAt)
	if err == nil && OnConversationSaved != nil && c.UserEmail != "" {
		OnConversationSaved(c.UserEmail)
	}
	return err
}

// OnConversationSaved, when set, is called with the account whose conversation
// list just gained an answer. An answer whose page the reader left keeps being
// written server-side, and the open sessions learn it landed from this rather
// than by polling the list. Wired in bootstrap, like OnInboxChanged.
var OnConversationSaved func(userID string)

func GetConversation(id string) (*Conversation, error) {
	var c Conversation
	var stats, about []byte
	err := DB.QueryRow(`
		SELECT id, user_email, query, rewritten_query, answer, structured_answer, sources, error, message, trace_id, duration_ms, created_at, stats, about,
		       COALESCE(parent_conversation_id::text, '')
		FROM conversations WHERE id = $1
	`, id).Scan(&c.ID, &c.UserEmail, &c.Query, &c.RewrittenQuery, &c.Answer, &c.StructuredAnswer, &c.Sources, &c.Error, &c.Message, &c.TraceID, &c.DurationMs, &c.CreatedAt, &stats, &about,
		&c.ParentConversationID)
	if err != nil {
		return nil, err
	}
	if len(stats) > 0 {
		c.Stats = stats
	}
	if len(about) > 0 {
		c.About = about
	}
	return &c, nil
}

// ListFollowUps returns the follow-ups saved under the conversation rootID,
// oldest first, leaving out those that failed. Callers check that the root
// belongs to the reader; only follow-ups of the root's own account are read.
func ListFollowUps(rootID string) ([]Conversation, error) {
	rows, err := DB.Query(`
		SELECT c.id, c.user_email, c.query, c.rewritten_query, c.answer, c.structured_answer, c.sources, c.error, c.message, c.trace_id, c.duration_ms, c.created_at, c.stats, c.about
		FROM conversations c
		JOIN conversations root ON root.id = c.parent_conversation_id
		WHERE c.parent_conversation_id = $1 AND c.user_email = root.user_email
		  AND COALESCE(c.error, '') = ''
		ORDER BY c.created_at, c.id
	`, rootID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Conversation
	for rows.Next() {
		var c Conversation
		var stats, about []byte
		if err := rows.Scan(&c.ID, &c.UserEmail, &c.Query, &c.RewrittenQuery, &c.Answer, &c.StructuredAnswer, &c.Sources, &c.Error, &c.Message, &c.TraceID, &c.DurationMs, &c.CreatedAt, &stats, &about); err != nil {
			return nil, err
		}
		if len(stats) > 0 {
			c.Stats = stats
		}
		if len(about) > 0 {
			c.About = about
		}
		c.ParentConversationID = rootID
		out = append(out, c)
	}
	return out, rows.Err()
}

func ListConversationsByUser(email string) ([]ConversationSummary, error) {
	rows, err := DB.Query(`
		SELECT id, query, error, created_at
		FROM conversations WHERE user_email = $1 AND parent_conversation_id IS NULL
		ORDER BY created_at DESC
	`, email)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var convos []ConversationSummary
	for rows.Next() {
		var s ConversationSummary
		if err := rows.Scan(&s.ID, &s.Query, &s.Error, &s.CreatedAt); err != nil {
			return nil, err
		}
		convos = append(convos, s)
	}
	return convos, rows.Err()
}

func RenameConversation(id, query string) error {
	_, err := DB.Exec(`UPDATE conversations SET query = $1 WHERE id = $2`, query, id)
	return err
}

// DeleteConversation deletes a conversation and the follow-ups saved under it.
// Only follow-ups of its own account go, the ones ListFollowUps shows with it.
func DeleteConversation(id string) error {
	_, err := DB.Exec(`
		DELETE FROM conversations c
		USING conversations root
		WHERE root.id = $1 AND c.user_email = root.user_email
		  AND (c.id = root.id OR c.parent_conversation_id = root.id)
	`, id)
	return err
}

// DeleteConversationsByUser deletes those of ids that are email's, each with
// its follow-ups, and returns how many rows went, follow-ups included.
func DeleteConversationsByUser(ids []string, email string) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	result, err := DB.Exec(`
		DELETE FROM conversations
		WHERE user_email = $2
		  AND (id = ANY($1::uuid[]) OR parent_conversation_id = ANY($1::uuid[]))
	`, pq.Array(ids), email)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

// nullableStatsJSON stores an empty document as SQL NULL rather than invalid JSON.
func nullableStatsJSON(b json.RawMessage) interface{} {
	if len(b) == 0 {
		return nil
	}
	return []byte(b)
}

// SetConversationFeedback records the reader's rating of an answer.
func SetConversationFeedback(id, score string) error {
	_, err := DB.Exec(`UPDATE conversations SET feedback_score = $2, feedback_at = NOW() WHERE id = $1`, id, score)
	return err
}
