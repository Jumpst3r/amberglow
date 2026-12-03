package db

import (
	"encoding/json"
	"time"
)

// SecurityEvent is one row of the security event log (see backend/secevent,
// which is the only writer). Account fields hold logsafe.User references.
type SecurityEvent struct {
	ID         int64           `json:"id"`
	CreatedAt  time.Time       `json:"created_at"`
	Event      string          `json:"event"`
	Outcome    string          `json:"outcome"`
	SubjectRef string          `json:"subject_ref"`
	ActorRef   string          `json:"actor_ref"`
	Provider   string          `json:"provider"`
	Target     string          `json:"target"`
	Reason     string          `json:"reason"`
	ClientIP   string          `json:"client_ip"`
	UserAgent  string          `json:"user_agent"`
	RequestID  string          `json:"request_id"`
	Detail     json.RawMessage `json:"detail"`
}

// InsertSecurityEvent appends one event. Detail may be nil.
func InsertSecurityEvent(e SecurityEvent) error {
	detail := e.Detail
	if len(detail) == 0 {
		detail = json.RawMessage("{}")
	}
	_, err := DB.Exec(`
		INSERT INTO security_events
			(event, outcome, subject_ref, actor_ref, provider, target, reason, client_ip, user_agent, request_id, detail)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
	`, e.Event, e.Outcome, e.SubjectRef, e.ActorRef, e.Provider, e.Target, e.Reason, e.ClientIP, e.UserAgent, e.RequestID, []byte(detail))
	return err
}

// ListSecurityEvents returns events newest first. A non-empty ref matches
// events where the account was either the subject or the actor.
func ListSecurityEvents(ref string, limit, offset int) ([]SecurityEvent, int, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}
	const where = `WHERE ($1 = '' OR subject_ref = $1 OR actor_ref = $1)`
	var total int
	if err := DB.QueryRow(`SELECT COUNT(*) FROM security_events `+where, ref).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := DB.Query(`
		SELECT id, created_at, event, outcome, subject_ref, actor_ref, provider, target, reason,
		       client_ip, user_agent, request_id, detail
		FROM security_events `+where+`
		ORDER BY created_at DESC, id DESC LIMIT $2 OFFSET $3
	`, ref, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []SecurityEvent{}
	for rows.Next() {
		var e SecurityEvent
		if err := rows.Scan(&e.ID, &e.CreatedAt, &e.Event, &e.Outcome, &e.SubjectRef, &e.ActorRef,
			&e.Provider, &e.Target, &e.Reason, &e.ClientIP, &e.UserAgent, &e.RequestID, &e.Detail); err != nil {
			return nil, 0, err
		}
		out = append(out, e)
	}
	return out, total, rows.Err()
}

// PruneSecurityEvents deletes events older than retainDays and returns how
// many went.
func PruneSecurityEvents(retainDays int) (int64, error) {
	if retainDays <= 0 {
		retainDays = 365
	}
	cutoff := time.Now().Add(-time.Duration(retainDays) * 24 * time.Hour)
	res, err := DB.Exec(`DELETE FROM security_events WHERE created_at < $1`, cutoff)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, nil
}
