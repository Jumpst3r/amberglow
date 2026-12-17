package db

import (
	"encoding/json"
	"github.com/lib/pq"
	"time"
)

// Direct notification kinds.
const (
	// NotifyAccountApproved tells a new user they are in.
	NotifyAccountApproved = "account_approved"
	// NotifySignupWaiting tells the admin someone joined the queue.
	NotifySignupWaiting = "signup_waiting"
	// NotifySignupJoined tells the admins someone created an account and was
	// let in straight away (open sign-up, an invite, a shared collection).
	NotifySignupJoined = "signup_joined"
	// NotifySignupOverdue tells the admin a request has waited past the
	// promised review time.
	NotifySignupOverdue = "signup_overdue"
	// NotifyAICreditsWarning tells a user they have used most of their
	// monthly AI credits. The value predates credits and stays as stored.
	NotifyAICreditsWarning = "token_budget_warning"
	// NotifyDiscoveryPicks tells a user the scheduled ranking pass found new
	// top recommendations in one of their collections.
	NotifyDiscoveryPicks = "discovery_picks"
	// NotifyFollowedAuthorWorks tells a user an author they follow has
	// published something new.
	NotifyFollowedAuthorWorks = "discovery_authors"
	// NotifyDiscoveryWatch tells a user a topic they watch has new matches.
	NotifyDiscoveryWatch = "discovery_watch"
	// NotifyDiscoveryDigest is the weekly discovery digest. It is email only:
	// it never lands in the inbox, which already announced what it collects.
	NotifyDiscoveryDigest = "discovery_digest"
)

// DirectNotification is addressed to one account, as opposed to the inbox's
// collection activity which is derived from shared collections.
type DirectNotification struct {
	ID        int64           `json:"id"`
	Kind      string          `json:"kind"`
	Detail    json.RawMessage `json:"detail"`
	CreatedAt time.Time       `json:"created_at"`
}

// NotifyUser adds a direct notification.
func NotifyUser(userID, kind string, detail map[string]any) error {
	if detail == nil {
		detail = map[string]any{}
	}
	b, err := json.Marshal(detail)
	if err != nil {
		b = []byte("{}")
	}
	tx, err := DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`INSERT INTO user_notifications (user_id, kind, detail) VALUES ($1, $2, $3)`, userID, kind, b); err != nil {
		return err
	}
	queued, err := queueEmail(tx, userID, kind, b)
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if queued && OnEmailQueued != nil {
		OnEmailQueued()
	}
	notifyInboxChanged(userID)
	return nil
}

// CountRecentNotifications counts userID's notifications of the given kinds
// created in the last window.
func CountRecentNotifications(userID string, kinds []string, window time.Duration) (int, error) {
	var n int
	err := DB.QueryRow(`SELECT COUNT(*) FROM user_notifications
		WHERE user_id = $1 AND kind = ANY($2::text[]) AND created_at > NOW() - make_interval(secs => $3)`,
		userID, pq.Array(kinds), window.Seconds()).Scan(&n)
	return n, err
}

// NotifyUserOncePerMonth adds a notification unless one of the same kind was
// sent this calendar month. For budget warnings, which every AI request could
// otherwise trigger.
func NotifyUserOncePerMonth(userID, kind string, detail map[string]any) error {
	var exists bool
	if err := DB.QueryRow(`
		SELECT EXISTS(SELECT 1 FROM user_notifications
			WHERE user_id = $1 AND kind = $2 AND created_at >= date_trunc('month', NOW()))
	`, userID, kind).Scan(&exists); err != nil || exists {
		return err
	}
	return NotifyUser(userID, kind, detail)
}

// ListDirectNotifications returns one account's direct notifications, newest
// first, leaving out those at or before `after` (zero: none left out).
func ListDirectNotifications(userID string, limit int, after time.Time) ([]DirectNotification, error) {
	if limit <= 0 {
		limit = 40
	}
	rows, err := DB.Query(`
		SELECT id, kind, detail, created_at FROM user_notifications
		WHERE user_id = $1 AND ($3::timestamptz IS NULL OR created_at > $3)
		ORDER BY created_at DESC LIMIT $2
	`, userID, limit, nullableTime(after))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []DirectNotification{}
	for rows.Next() {
		var n DirectNotification
		if err := rows.Scan(&n.ID, &n.Kind, &n.Detail, &n.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// CountDirectNotificationsSince counts direct notifications after since (all
// of them for the zero time), for the inbox badge.
func CountDirectNotificationsSince(userID string, since time.Time) (int, error) {
	var n int
	err := DB.QueryRow(`
		SELECT COUNT(*) FROM user_notifications
		WHERE user_id = $1 AND ($2::timestamptz IS NULL OR created_at > $2)
	`, userID, nullableTime(since)).Scan(&n)
	return n, err
}

// OverdueSignup is a pending account that has waited past the threshold and
// has not yet been alerted on.
type OverdueSignup struct {
	UserID    string    `json:"user_id"`
	CreatedAt time.Time `json:"created_at"`
}

// ClaimOverdueSignups marks pending accounts older than after as alerted and
// returns them. The update is the claim, so with several replicas each
// account is alerted once.
func ClaimOverdueSignups(after time.Duration) ([]OverdueSignup, error) {
	rows, err := DB.Query(`
		UPDATE users SET overdue_alerted_at = NOW()
		WHERE status = $1 AND overdue_alerted_at IS NULL AND created_at < NOW() - make_interval(secs => $2)
		RETURNING user_id, created_at
	`, UserStatusPending, after.Seconds())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []OverdueSignup{}
	for rows.Next() {
		var o OverdueSignup
		if err := rows.Scan(&o.UserID, &o.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// NotifiedDiscoveryDOIs returns the lower-cased DOIs userID has already been
// told about since the given instant, in a discovery_picks notification or a
// weekly digest, so a paper that drops out of the top of a feed and climbs
// back is not announced twice, and one the digest named is not announced
// again in the inbox.
func NotifiedDiscoveryDOIs(userID string, since time.Time) (map[string]bool, error) {
	rows, err := DB.Query(`
		SELECT DISTINCT lower(doi) FROM user_notifications n,
			jsonb_array_elements_text(COALESCE(n.detail->'dois', '[]'::jsonb)) AS doi
		WHERE n.user_id = $1 AND n.kind = $2 AND n.created_at > $3
		UNION
		SELECT doi FROM discovery_digest_items WHERE user_id = $1 AND sent_at > $3
	`, userID, NotifyDiscoveryPicks, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var doi string
		if err := rows.Scan(&doi); err != nil {
			return nil, err
		}
		out[doi] = true
	}
	return out, rows.Err()
}
