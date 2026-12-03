package db

import (
	"encoding/json"
	"time"
)

// AuditEntry is one administrative action: what was done, when, and by which
// admin (Actor, empty for entries logged before it was recorded).
type AuditEntry struct {
	ID        int64           `json:"id"`
	CreatedAt time.Time       `json:"created_at"`
	Actor     string          `json:"actor"`
	Action    string          `json:"action"`
	Target    string          `json:"target"`
	Detail    json.RawMessage `json:"detail"`
}

// RecordAdminAction appends to the action log. Best effort: a failed write is
// returned for logging but must never undo the action it describes.
func RecordAdminAction(actor, action, target string, detail map[string]any) error {
	if detail == nil {
		detail = map[string]any{}
	}
	b, err := json.Marshal(detail)
	if err != nil {
		b = []byte("{}")
	}
	_, err = DB.Exec(`INSERT INTO admin_audit (actor, action, target, detail) VALUES ($1, $2, $3, $4)`, actor, action, target, b)
	return err
}

// ListAdminActions returns the log newest first, optionally filtered to one
// target (an account id, an invite id).
func ListAdminActions(target string, limit, offset int) ([]AuditEntry, int, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	var total int
	if err := DB.QueryRow(`SELECT COUNT(*) FROM admin_audit WHERE ($1 = '' OR target = $1)`, target).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := DB.Query(`
		SELECT id, created_at, actor, action, target, detail FROM admin_audit
		WHERE ($1 = '' OR target = $1)
		ORDER BY created_at DESC, id DESC LIMIT $2 OFFSET $3
	`, target, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []AuditEntry{}
	for rows.Next() {
		var e AuditEntry
		if err := rows.Scan(&e.ID, &e.CreatedAt, &e.Actor, &e.Action, &e.Target, &e.Detail); err != nil {
			return nil, 0, err
		}
		out = append(out, e)
	}
	return out, total, rows.Err()
}
