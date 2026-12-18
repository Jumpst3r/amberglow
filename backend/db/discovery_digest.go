package db

import (
	"database/sql"
	"errors"
	"time"

	"github.com/lib/pq"
)

// ── The weekly discovery digest ─────────────────────────────────────────────
//
// See migration 000107. The digest rides the email outbox like any other
// notification email (kind NotifyDiscoveryDigest, which needs the account's
// opt-in), but it never lands in the inbox: what it collects was announced
// there already, or is in the feeds.

// Digest modes (users.discovery_digest).
const (
	DigestOff    = "off"
	DigestWeekly = "weekly"
)

// ErrInvalidDigestSettings is returned for a mode or day out of range.
var ErrInvalidDigestSettings = errors.New("db: invalid digest settings")

// DigestSettings is one account's digest choice and what it depends on.
type DigestSettings struct {
	Mode string `json:"mode"`
	// Day is the local weekday it is sent on, 0 Sunday … 6 Saturday.
	Day      int    `json:"day"`
	Timezone string `json:"timezone"`
	// EmailReady is whether the account can receive it at all: a verified
	// notification address with email notifications turned on.
	EmailReady bool       `json:"email_ready"`
	SentAt     *time.Time `json:"sent_at,omitempty"`
}

// GetDigestSettings returns the account's digest settings.
func GetDigestSettings(userID string) (DigestSettings, error) {
	var s DigestSettings
	var sent sql.NullTime
	err := DB.QueryRow(`
		SELECT discovery_digest, digest_day, timezone,
		       (email <> '' AND email_verified AND notify_email_opt_in), digest_sent_at
		FROM users WHERE user_id = $1`, userID,
	).Scan(&s.Mode, &s.Day, &s.Timezone, &s.EmailReady, &sent)
	if err == sql.ErrNoRows {
		return s, ErrUserNotFound
	}
	if sent.Valid {
		t := sent.Time
		s.SentAt = &t
	}
	return s, err
}

// SetDigestSettings records the account's digest choice. timezone is stored
// as given; the caller validates it.
func SetDigestSettings(userID, mode string, day int, timezone string) error {
	if (mode != DigestOff && mode != DigestWeekly) || day < 0 || day > 6 || len(timezone) > 64 {
		return ErrInvalidDigestSettings
	}
	res, err := DB.Exec(`UPDATE users SET discovery_digest = $2, digest_day = $3, timezone = $4 WHERE user_id = $1`,
		userID, mode, day, timezone)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrUserNotFound
	}
	return nil
}

// DisableDigest turns the digest off, reporting whether it was on. The
// unsubscribe link calls it; a second click finds it already off.
func DisableDigest(userID string) (bool, error) {
	res, err := DB.Exec(`UPDATE users SET discovery_digest = 'off' WHERE user_id = $1 AND discovery_digest <> 'off'`, userID)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// DigestEnabled reports whether the account still wants the digest by email
// right now: weekly, opted in to notification emails, with a verified
// address. The sender checks it again, since a digest can wait in the outbox.
func DigestEnabled(userID string) (bool, error) {
	var on bool
	err := DB.QueryRow(`
		SELECT discovery_digest = 'weekly' AND notify_email_opt_in AND email <> '' AND email_verified
		FROM users WHERE user_id = $1`, userID).Scan(&on)
	if err == sql.ErrNoRows {
		return false, nil
	}
	return on, err
}

// DigestCandidate is an account the digest job considers this tick.
type DigestCandidate struct {
	UserID   string
	Day      int
	Timezone string
	SentAt   *time.Time
}

// ListDigestCandidates returns approved accounts taking the digest, able to
// receive it, seen within DigestActiveWindow, and not sent one within
// minGap, longest-waiting first, at most limit. Whether today is their day is
// the caller's call: it depends on their time zone.
func ListDigestCandidates(minGap time.Duration, limit int) ([]DigestCandidate, error) {
	rows, err := DB.Query(`
		SELECT user_id, digest_day, timezone, digest_sent_at FROM users
		WHERE status = $1 AND discovery_digest = 'weekly'
		  AND notify_email_opt_in AND email <> '' AND email_verified
		  AND last_seen_at > NOW() - make_interval(secs => $2)
		  AND (digest_sent_at IS NULL OR digest_sent_at < NOW() - make_interval(secs => $3))
		ORDER BY digest_sent_at NULLS FIRST, user_id
		LIMIT $4
	`, UserStatusApproved, DigestActiveWindow.Seconds(), minGap.Seconds(), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DigestCandidate
	for rows.Next() {
		var c DigestCandidate
		var sent sql.NullTime
		if err := rows.Scan(&c.UserID, &c.Day, &c.Timezone, &sent); err != nil {
			return nil, err
		}
		if sent.Valid {
			t := sent.Time
			c.SentAt = &t
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// DigestedDOIs returns the DOIs digests have named to userID since since.
func DigestedDOIs(userID string, since time.Time) (map[string]bool, error) {
	rows, err := DB.Query(`SELECT doi FROM discovery_digest_items WHERE user_id = $1 AND sent_at > $2`, userID, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var d string
		if err := rows.Scan(&d); err != nil {
			return nil, err
		}
		out[d] = true
	}
	return out, rows.Err()
}

// SeenInboxDiscoveryDOIs returns the DOIs named in discovery notifications
// (top picks, followed authors, topic watches) created since since that the
// reader has already seen, by opening the inbox after they arrived. The digest
// does not repeat a paper the reader was told about and saw.
func SeenInboxDiscoveryDOIs(userID string, since time.Time) (map[string]bool, error) {
	rows, err := DB.Query(`
		SELECT DISTINCT lower(doi) FROM user_notifications n
		JOIN user_preferences p ON p.user_id = n.user_id
		CROSS JOIN LATERAL jsonb_array_elements_text(COALESCE(n.detail->'dois', '[]'::jsonb)) AS doi
		WHERE n.user_id = $1 AND n.kind = ANY($2) AND n.created_at > $3
		  AND p.notifications_seen_at IS NOT NULL AND n.created_at <= p.notifications_seen_at
	`, userID, pq.Array([]string{NotifyDiscoveryPicks, NotifyFollowedAuthorWorks, NotifyDiscoveryWatch}), since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var d string
		if err := rows.Scan(&d); err != nil {
			return nil, err
		}
		out[d] = true
	}
	return out, rows.Err()
}

// QueueDigest queues one digest email (first attempt after delay), records the
// DOIs it names and stamps the account's digest as sent, in one transaction.
// It reports whether an email was queued: an account that lost its address or
// opt-in meanwhile queues nothing, and nothing is recorded but the stamp.
func QueueDigest(userID string, detail []byte, dois []string, delay time.Duration) (bool, error) {
	tx, err := DB.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback() //nolint:errcheck
	queued, err := queueEmailAfter(tx, userID, NotifyDiscoveryDigest, detail, delay)
	if err != nil {
		return false, err
	}
	if queued && len(dois) > 0 {
		if _, err := tx.Exec(`
			INSERT INTO discovery_digest_items (user_id, doi, sent_at)
			SELECT $1, d, NOW() FROM unnest($2::text[]) AS d
			ON CONFLICT (user_id, doi) DO UPDATE SET sent_at = NOW()
		`, userID, pq.Array(lowerDOIs(dois))); err != nil {
			return false, err
		}
	}
	if _, err := tx.Exec(`UPDATE users SET digest_sent_at = NOW() WHERE user_id = $1`, userID); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	if queued && OnEmailQueued != nil && delay <= 0 {
		OnEmailQueued()
	}
	return queued, nil
}

// MarkDigestSkipped stamps the account's digest as handled this week with
// nothing sent: nothing qualified, and an empty digest is never sent.
func MarkDigestSkipped(userID string) error {
	_, err := DB.Exec(`UPDATE users SET digest_sent_at = NOW() WHERE user_id = $1`, userID)
	return err
}

// PruneDigestItems forgets digest items older than age.
func PruneDigestItems(age time.Duration) error {
	_, err := DB.Exec(`DELETE FROM discovery_digest_items WHERE sent_at < NOW() - make_interval(secs => $1)`, age.Seconds())
	return err
}

// DigestPaper is one paper as a digest names it.
type DigestPaper struct {
	DOI     string `json:"doi"`
	Title   string `json:"title"`
	Authors string `json:"authors,omitempty"`
	Venue   string `json:"venue,omitempty"`
	Year    string `json:"year,omitempty"`
	// Why is the one-line reason: the model's, or the strongest signal.
	Why string `json:"why,omitempty"`
	// Collection is where "open in Discover" leads; with Unscoped, the paper
	// belongs to no one collection and the link leads to Discover's front.
	Collection string `json:"collection"`
	Unscoped   bool   `json:"unscoped,omitempty"`
}

// DigestSection is one collection's papers in a digest.
type DigestSection struct {
	Collection string        `json:"collection"`
	Papers     []DigestPaper `json:"papers"`
}

// DigestDetail is what a queued digest email carries: everything it renders
// from, fixed when it was built.
type DigestDetail struct {
	Sections []DigestSection `json:"sections"`
	Authors  []DigestPaper   `json:"authors,omitempty"`
	Watches  []DigestPaper   `json:"watches,omitempty"`
}

// Papers is every paper the digest names, in order.
func (d DigestDetail) Papers() []DigestPaper {
	var out []DigestPaper
	for _, s := range d.Sections {
		out = append(out, s.Papers...)
	}
	out = append(out, d.Authors...)
	return append(out, d.Watches...)
}

// CollectionInteraction scores how much a reader has worked in each of their
// collections since a moment, so the digest can lead with, and keep to, the
// collections they actually use. The key is the collection path exactly as
// documents carry it ("" for unfiled papers); a collection with no activity
// is absent.
//
// Every signal is the reader's own: papers they added, opened or read,
// highlights and notes they wrote, and their visits to and answers in a
// collection's Discover feed. Activity in the last week counts double, and
// each signal is capped per collection, so a bulk import of five hundred
// papers cannot outweigh a week of reading.
func CollectionInteraction(userID string, since time.Time) (map[string]float64, error) {
	rows, err := DB.Query(`
		WITH own AS (
			-- One row per (paper, collection it is filed under): work on a
			-- paper in two collections is work in both.
			SELECT d.id, d.user_id, p.path AS collection,
			       d.created_at, d.opened_at, d.reading_progress_updated_at
			FROM documents d
			CROSS JOIN LATERAL `+docCollectionPaths+` AS p(path)
			WHERE `+accessibleDocsPredicate+`
		),
		events AS (
			-- Papers the reader added.
			SELECT collection, 'added' AS kind, created_at AS at, 1.0 AS weight
			FROM own WHERE user_id = $1 AND created_at > $2
			UNION ALL
			-- Papers they opened for the first time.
			SELECT collection, 'opened', opened_at, 2.0
			FROM own WHERE user_id = $1 AND opened_at > $2
			UNION ALL
			-- Papers they kept reading.
			SELECT collection, 'read', reading_progress_updated_at, 3.0
			FROM own WHERE user_id = $1 AND reading_progress_updated_at > $2
			UNION ALL
			SELECT o.collection, 'highlight', h.created_at, 1.0
			FROM highlights h JOIN own o ON o.id = h.document_id
			WHERE h.user_id = $1 AND h.created_at > $2
			UNION ALL
			SELECT o.collection, 'note', n.updated_at, 3.0
			FROM document_notes n JOIN own o ON o.id = n.document_id
			WHERE n.updated_by = $1 AND n.updated_at > $2
			UNION ALL
			-- The two most recent visits to the collection's feed.
			SELECT collection, 'visit', seen_at, 4.0
			FROM discovery_visits WHERE user_id = $1 AND seen_at > $2
			UNION ALL
			SELECT collection, 'visit', previous_seen_at, 4.0
			FROM discovery_visits WHERE user_id = $1 AND previous_seen_at > $2
			UNION ALL
			-- Papers they saved or hid in Discover.
			SELECT collection, 'feedback', created_at, 2.0
			FROM discovery_feedback WHERE user_id = $1 AND created_at > $2
		),
		per_kind AS (
			SELECT collection, kind,
			       SUM(weight * CASE WHEN at > NOW() - INTERVAL '7 days' THEN 2 ELSE 1 END) AS score
			FROM events
			GROUP BY collection, kind
		)
		SELECT collection, SUM(LEAST(score, CASE kind
		           WHEN 'added' THEN 12 WHEN 'highlight' THEN 20 WHEN 'feedback' THEN 20
		           ELSE 40 END))
		FROM per_kind
		GROUP BY collection
	`, userID, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]float64{}
	for rows.Next() {
		var c string
		var s float64
		if err := rows.Scan(&c, &s); err != nil {
			return nil, err
		}
		out[c] = s
	}
	return out, rows.Err()
}
