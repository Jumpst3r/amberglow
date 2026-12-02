package db

import (
	"fmt"
	"time"
)

// ── Scheduling discovery rankings ───────────────────────────────────────────
//
// The LLM ranking pass runs as a background job rather than inside the request
// that opens the discovery page (see backend/discovery/schedule.go for when a
// pass is due, and backend/user/discovery_ranking.go for what runs it). This
// file is the storage half: the queue the sweeper writes into and the worker
// drains, plus the two reads the sweeper needs to decide what is due.
//
// The queue is keyed by (user, collection), the unit a ranking speaks for.
// Enqueueing something already queued is a no-op — two library changes a
// minute apart are one pending question, and a row that is already there is
// also what stops the sweeper re-asking every pass.

// DiscoveryRankingRequest is one queued ranking pass.
type DiscoveryRankingRequest struct {
	UserID     string
	Collection string
	// Reason is the scheduling rule that asked for this pass, for the logs.
	Reason string
	// Forced skips the "cached ranking still covers this feed" check: the
	// reader pressed refresh and is waiting for a different answer.
	Forced bool
	// Attempts is how many times this pass has already failed.
	Attempts int
}

// EnqueueDiscoveryRanking queues a ranking pass for one collection.
//
// A collection already in the queue keeps its place: the reason and the
// enqueue time stay as they were, because the first rule to notice is the one
// worth recording. Forcing is the one thing that upgrades an existing row —
// a reader asking for a fresh pass must not be answered by one that was about
// to reuse the cache — and it also clears any backoff, since a person is now
// waiting on it.
func EnqueueDiscoveryRanking(userID, collection, reason string, forced bool) error {
	_, err := DB.Exec(`
		INSERT INTO discovery_ranking_queue (user_id, collection, reason, forced)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (user_id, collection) DO UPDATE
		SET forced    = discovery_ranking_queue.forced OR EXCLUDED.forced,
		    reason    = CASE WHEN EXCLUDED.forced THEN EXCLUDED.reason
		                     ELSE discovery_ranking_queue.reason END,
		    run_after = CASE WHEN EXCLUDED.forced THEN NOW()
		                     ELSE discovery_ranking_queue.run_after END,
		    attempts  = CASE WHEN EXCLUDED.forced THEN 0
		                     ELSE discovery_ranking_queue.attempts END
	`, userID, collection, reason, forced)
	return err
}

// ClaimDiscoveryRankingBatch claims up to batchSize due passes for claimedBy,
// using SELECT FOR UPDATE SKIP LOCKED so several worker replicas can drain the
// queue without ranking the same collection twice.
func ClaimDiscoveryRankingBatch(batchSize int, claimedBy string) ([]DiscoveryRankingRequest, error) {
	rows, err := DB.Query(`
		UPDATE discovery_ranking_queue q
		SET claimed_at = NOW(), claimed_by = $2
		WHERE (q.user_id, q.collection) IN (
			SELECT user_id, collection FROM discovery_ranking_queue
			WHERE claimed_at IS NULL AND run_after <= NOW()
			ORDER BY forced DESC, run_after, enqueued_at
			LIMIT $1
			FOR UPDATE SKIP LOCKED
		)
		RETURNING q.user_id, q.collection, q.reason, q.forced, q.attempts
	`, batchSize, claimedBy)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []DiscoveryRankingRequest
	for rows.Next() {
		var r DiscoveryRankingRequest
		if err := rows.Scan(&r.UserID, &r.Collection, &r.Reason, &r.Forced, &r.Attempts); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// FinishDiscoveryRanking removes a completed pass from the queue.
func FinishDiscoveryRanking(userID, collection string) error {
	_, err := DB.Exec(`
		DELETE FROM discovery_ranking_queue WHERE user_id = $1 AND collection = $2
	`, userID, collection)
	return err
}

// RetryDiscoveryRanking releases a failed pass back into the queue, held out
// of it for retryAfter.
//
// The row stays whatever happens, which is deliberate: it is the record that
// this collection has already been asked about, so a collection whose ranking
// keeps failing is retried on its own backoff rather than re-enqueued by every
// sweep. A caller that has given up passes a long retryAfter — the weekly
// refresh will come back to it eventually.
func RetryDiscoveryRanking(userID, collection, errMsg string, retryAfter time.Duration) error {
	_, err := DB.Exec(`
		UPDATE discovery_ranking_queue
		SET claimed_at = NULL,
		    claimed_by = '',
		    forced     = FALSE,
		    attempts   = attempts + 1,
		    last_error = $3,
		    run_after  = NOW() + $4::interval
		WHERE user_id = $1 AND collection = $2
	`, userID, collection, errMsg, retryAfter.String())
	return err
}

// HoldDiscoveryRanking parks a pass that had nothing to do, without counting it
// as a failure.
//
// It exists for the collection that looked due and turned out to have an empty
// feed. Deleting the row would let the next sweep queue it straight back —
// nothing about the collection has changed, so it would look just as due — and
// the pair would trade the same non-answer every hour. The row stays and waits.
func HoldDiscoveryRanking(userID, collection, note string, hold time.Duration) error {
	_, err := DB.Exec(`
		UPDATE discovery_ranking_queue
		SET claimed_at = NULL,
		    claimed_by = '',
		    forced     = FALSE,
		    last_error = $3,
		    run_after  = NOW() + $4::interval
		WHERE user_id = $1 AND collection = $2
	`, userID, collection, note, hold.String())
	return err
}

// ReclaimStaleDiscoveryRankings returns claimed passes to the queue when the
// replica holding them appears to have died.
func ReclaimStaleDiscoveryRankings(staleAfter time.Duration) (int, error) {
	res, err := DB.Exec(`
		UPDATE discovery_ranking_queue
		SET claimed_at = NULL, claimed_by = ''
		WHERE claimed_at IS NOT NULL AND claimed_at < NOW() - $1::interval
	`, staleAfter.String())
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

// CountDueDiscoveryRankings is how much ranking work is waiting. The worker
// logs it; the container scaler asks Postgres the same question directly.
func CountDueDiscoveryRankings() (int, error) {
	var n int
	err := DB.QueryRow(`
		SELECT COUNT(*) FROM discovery_ranking_queue
		WHERE claimed_at IS NULL AND run_after <= NOW()
	`).Scan(&n)
	return n, err
}

// DiscoveryRankingQueued reports whether a pass for this collection is queued
// or in flight, which is what the discovery page shows as "ranking…".
func DiscoveryRankingQueued(userID, collection string) (bool, error) {
	var queued bool
	err := DB.QueryRow(`
		SELECT EXISTS (
			SELECT 1 FROM discovery_ranking_queue
			WHERE user_id = $1 AND collection = $2 AND run_after <= NOW()
		)
	`, userID, collection).Scan(&queued)
	return queued, err
}

// ListQueuedDiscoveryRankings returns the collections of one user that already
// have a pass queued, so the sweeper does not have to ask per collection.
func ListQueuedDiscoveryRankings(userID string) (map[string]bool, error) {
	rows, err := DB.Query(`
		SELECT collection FROM discovery_ranking_queue WHERE user_id = $1
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		out[name] = true
	}
	return out, rows.Err()
}

// ── What the sweeper reads ──────────────────────────────────────────────────

// DiscoveryRankingTimes is when one collection's ranking was generated and
// when a pass last concluded over it.
type DiscoveryRankingTimes struct {
	RankedAt  time.Time
	CheckedAt time.Time
}

// ListDiscoveryRankingTimes returns those timestamps for every collection of
// one user that has ever been ranked, keyed by collection name.
func ListDiscoveryRankingTimes(userID string) (map[string]DiscoveryRankingTimes, error) {
	rows, err := DB.Query(`
		SELECT collection, created_at, checked_at
		FROM discovery_insights WHERE user_id = $1
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := map[string]DiscoveryRankingTimes{}
	for rows.Next() {
		var name string
		var t DiscoveryRankingTimes
		if err := rows.Scan(&name, &t.RankedAt, &t.CheckedAt); err != nil {
			return nil, err
		}
		out[name] = t
	}
	return out, rows.Err()
}

// TouchDiscoveryInsightsChecked records that a pass concluded over this
// collection without producing a new ranking — the cached one still spoke for
// the feed, so it was not worth a model call.
//
// Without this the collection would look due on every sweep for as long as its
// newest paper was newer than its ranking, and every sweep would rebuild the
// feed to reach the same conclusion.
func TouchDiscoveryInsightsChecked(userID, collection string) error {
	_, err := DB.Exec(`
		UPDATE discovery_insights SET checked_at = NOW()
		WHERE user_id = $1 AND collection = $2
	`, userID, collection)
	return err
}

// DiscoveryActiveWindow is how recently an account must have used the app for
// its collections to be ranked unprompted. Every pass is a model call, and a
// ranking refreshed for someone who is not there to read it is spent on
// nobody; when they come back, their first visit brings them back into the
// sweep (last_seen_at is stamped on every authenticated request).
const DiscoveryActiveWindow = 3 * 24 * time.Hour

// DigestActiveWindow is how long a reader who takes the weekly digest stays
// served without opening the app. The digest is how discovery reaches someone
// who does not open the app, so their collections keep being ranked, and their
// follows and watches looked up, as long as they have been back at all in
// this long.
const DigestActiveWindow = 180 * 24 * time.Hour

// discoveryActiveUser is the SQL test, over users u, for an account the
// scheduled discovery work serves: seen within DiscoveryActiveWindow, or a
// digest reader seen within DigestActiveWindow.
var discoveryActiveUser = fmt.Sprintf(`(u.last_seen_at > NOW() - make_interval(secs => %d)
	OR (u.discovery_digest = 'weekly' AND u.notify_email_opt_in AND u.email_verified
	    AND u.last_seen_at > NOW() - make_interval(secs => %d)))`,
	int64(DiscoveryActiveWindow.Seconds()), int64(DigestActiveWindow.Seconds()))

// ListDiscoveryRankingUsers returns the users whose libraries are worth
// sweeping: active ones (see discoveryActiveUser) who own a document
// or a collection, or have joined someone else's. An account with no library
// has no collection to rank, and there is no point paying a per-user query to
// find that out.
func ListDiscoveryRankingUsers() ([]string, error) {
	rows, err := DB.Query(`
		SELECT u.user_id FROM users u
		WHERE u.status = $1
		  AND `+discoveryActiveUser+`
		  AND (EXISTS (SELECT 1 FROM documents d WHERE d.user_id = u.user_id AND d.deleted_at IS NULL)
		    OR EXISTS (SELECT 1 FROM collections c WHERE c.owner_id = u.user_id)
		    OR EXISTS (SELECT 1 FROM collection_members m WHERE m.user_id = u.user_id))
		ORDER BY u.user_id
	`, UserStatusApproved)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// IsDiscoveryActiveUser reports whether userID has used the app within
// DiscoveryActiveWindow (or takes the digest and has within
// DigestActiveWindow), the same bar the sweep applies. Background triggers
// that rank outside the sweep (an import finishing, a Zotero sync, a citation
// backfill) check it so they do not rank for an absent reader either.
func IsDiscoveryActiveUser(userID string) (bool, error) {
	var active bool
	err := DB.QueryRow(`
		SELECT EXISTS(SELECT 1 FROM users u WHERE u.user_id = $1 AND `+discoveryActiveUser+`)
	`, userID).Scan(&active)
	return active, err
}
