package db

import (
	"database/sql"
	"encoding/json"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/logsafe"
	"time"
)

// emailPolicy says which notification kinds also go out by email, and whether
// that needs the account's notification opt-in.
//
// The approval email answers the person's own signup request, and the signup
// alerts go to admins whose job is to act on them, so those are sent to any
// verified address. Everything else is a notification the person did not ask
// for and goes out only with their opt-in.
var emailPolicy = map[string]struct{ needsOptIn bool }{
	NotifyAccountApproved:  {needsOptIn: false},
	NotifySignupWaiting:    {needsOptIn: false},
	NotifySignupJoined:     {needsOptIn: false},
	NotifySignupOverdue:    {needsOptIn: false},
	NotifyAICreditsWarning: {needsOptIn: true},
	NotifyDiscoveryDigest:  {needsOptIn: true},
}

// OnEmailQueued, when set, is called after a transaction that queued an email
// commits, so the sender can go now instead of at its next poll. It must not
// block.
var OnEmailQueued func()

// queueEmail adds an outbox row for a notification of kind to userID when the
// kind is emailable and the account has a verified address it may be sent
// to. It reports whether a row was added.
//
// For kinds that need no opt-in (the approval email, admin signup alerts) an
// account without a notification address falls back to the oldest verified
// address among its sign-in methods: an admin whose account predates
// notification addresses, or who cleared theirs, still hears about signups.
func queueEmail(tx *sql.Tx, userID, kind string, detail []byte) (bool, error) {
	return queueEmailAfter(tx, userID, kind, detail, 0)
}

// queueEmailAfter is queueEmail with the first send attempt held back by
// delay, so a batch queued at once (the weekly digests) goes out spread over
// time rather than in one burst.
func queueEmailAfter(tx *sql.Tx, userID, kind string, detail []byte, delay time.Duration) (bool, error) {
	p, ok := emailPolicy[kind]
	if !ok {
		return false, nil
	}
	res, err := tx.Exec(`
		INSERT INTO email_outbox (user_id, to_address, kind, detail, next_attempt_at)
		SELECT user_id, addr, $2, $3, NOW() + make_interval(secs => $5) FROM (
			SELECT u.user_id, u.notify_email_opt_in AS opt_in,
				CASE
					WHEN u.email <> '' AND u.email_verified THEN u.email
					WHEN NOT $4 THEN (
						SELECT lower(i.email) FROM user_identities i
						WHERE i.user_id = u.user_id AND i.email_verified AND i.email <> ''
						ORDER BY i.created_at ASC LIMIT 1)
				END AS addr
			FROM users u WHERE u.user_id = $1
		) s
		WHERE COALESCE(addr, '') <> '' AND (NOT $4 OR opt_in)
	`, userID, kind, detail, p.needsOptIn, delay.Seconds())
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	if n == 0 && !p.needsOptIn {
		// Not an error (the in-app notification still lands), but an email
		// the recipient expects silently not going out is what makes a
		// missing alert hard to explain.
		logging.Infof("email: %s for %q not queued: no verified address on the account", kind, logsafe.User(userID))
	}
	return n > 0, nil
}

// OutboxEmail is a queued email claimed for sending.
type OutboxEmail struct {
	ID        int64
	UserID    string
	To        string
	Kind      string
	Detail    json.RawMessage
	CreatedAt time.Time
	Attempts  int
}

// ClaimDueEmails claims up to limit due emails for lease. Claiming counts an
// attempt and moves the row's next attempt past the lease, so a second
// replica skips it, and a sender that dies mid-send leaves it to be retried
// once the lease runs out.
func ClaimDueEmails(limit int, lease time.Duration) ([]OutboxEmail, error) {
	rows, err := DB.Query(`
		UPDATE email_outbox SET attempts = attempts + 1,
			next_attempt_at = NOW() + make_interval(secs => $2)
		WHERE id IN (
			SELECT id FROM email_outbox
			WHERE sent_at IS NULL AND failed_at IS NULL AND next_attempt_at <= NOW()
			ORDER BY next_attempt_at, id
			LIMIT $1
			FOR UPDATE SKIP LOCKED
		)
		RETURNING id, user_id, to_address, kind, detail, created_at, attempts
	`, limit, lease.Seconds())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []OutboxEmail{}
	for rows.Next() {
		var e OutboxEmail
		if err := rows.Scan(&e.ID, &e.UserID, &e.To, &e.Kind, &e.Detail, &e.CreatedAt, &e.Attempts); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// MarkEmailSent records that the provider accepted the email.
func MarkEmailSent(id int64) error {
	_, err := DB.Exec(`UPDATE email_outbox SET sent_at = NOW(), last_error = '' WHERE id = $1`, id)
	return err
}

// RetryEmailAfter records a failed attempt and schedules the next one.
func RetryEmailAfter(id int64, after time.Duration, reason string) error {
	_, err := DB.Exec(`
		UPDATE email_outbox SET next_attempt_at = NOW() + make_interval(secs => $2), last_error = $3
		WHERE id = $1`, id, after.Seconds(), truncateError(reason))
	return err
}

// FailEmail gives up on an email for good.
func FailEmail(id int64, reason string) error {
	_, err := DB.Exec(`UPDATE email_outbox SET failed_at = NOW(), last_error = $2 WHERE id = $1`,
		id, truncateError(reason))
	return err
}

// PruneEmailOutbox deletes finished rows (sent or given up) older than age,
// so the table holds recent history for diagnosis and not every email ever.
func PruneEmailOutbox(age time.Duration) (int64, error) {
	res, err := DB.Exec(`
		DELETE FROM email_outbox
		WHERE (sent_at IS NOT NULL OR failed_at IS NOT NULL)
			AND created_at < NOW() - make_interval(secs => $1)`, age.Seconds())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func truncateError(s string) string {
	const max = 1000
	if len(s) > max {
		return s[:max]
	}
	return s
}
