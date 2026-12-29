package db

import (
	"database/sql"
	"errors"
	"sync"
	"time"
)

// ErrUserNotFound is returned when a user_id is not found in the users table.
var ErrUserNotFound = errors.New("user not found")

// UserStatus represents the approval status of a user account.
const (
	UserStatusPending  = "pending"
	UserStatusApproved = "approved"
	// UserStatusRejected is a signup request an admin turned down. It is not
	// "approved", so ApprovedRequired denies it like any other non-approved
	// status, and UpsertUser never overwrites it — signing in again does not
	// put the account back in the queue. An admin can still approve it later.
	UserStatusRejected = "rejected"
	// UserStatusSuspended is an approved account the admin has switched off.
	// Like "rejected" it fails the ApprovedRequired allowlist; unlike it, it
	// returns to "approved" when lifted.
	UserStatusSuspended = "suspended"
)

// UpsertUser registers a user on first login.
//   - If the user is not yet in the table they are inserted with status="pending"
//     (or "approved" for admin users to avoid a bootstrap deadlock where no one
//     can approve the first admin).
//   - If the user already exists their row is left unchanged and the current status
//     is returned.
//
// The DO NOTHING conflict strategy is intentional: once a row exists its status is
// managed exclusively by admins (via ApproveUser). We never overwrite it here.
//
// Returns the effective status and whether this call created the row.
func UpsertUser(userID, username string, isAdmin bool) (status string, created bool, err error) {
	if userID == "" {
		return "", false, ErrEmptyUserID
	}
	status = UserStatusPending
	if isAdmin {
		status = UserStatusApproved
	}
	res, err := DB.Exec(`
		INSERT INTO users (user_id, username, status, approved_at)
		VALUES ($1, $2, $3, CASE WHEN $3 = 'approved' THEN NOW() END)
		ON CONFLICT (user_id) DO NOTHING
	`, userID, username, status)
	if err != nil {
		return "", false, err
	}
	n, _ := res.RowsAffected()
	status, err = GetUserStatus(userID)
	return status, n > 0, err
}

// GetUserStatus returns the approval status of the user.
func GetUserStatus(userID string) (string, error) {
	var status string
	err := DB.QueryRow(`SELECT status FROM users WHERE user_id = $1`, userID).Scan(&status)
	if err == sql.ErrNoRows {
		return "", ErrUserNotFound
	}
	if err != nil {
		return "", err
	}
	return status, nil
}

// SharesSwitchedOff reports whether userID's share links must stop serving:
// an admin has suspended (or rejected) the account. The links themselves are
// left as they are, so lifting a suspension brings them back. An account
// without a users row is not switched off: deleting an account removes its
// links, and nothing else is known about it.
func SharesSwitchedOff(userID string) (bool, error) {
	status, err := GetUserStatus(userID)
	if errors.Is(err, ErrUserNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return status == UserStatusSuspended || status == UserStatusRejected, nil
}

// GetTokenVersion returns the current token generation counter for a user.
// It is embedded in issued JWTs and compared on validation; a mismatch means
// the token was issued before a session revocation and must be rejected.
func GetTokenVersion(userID string) (int, error) {
	var v int
	err := DB.QueryRow(`SELECT token_version FROM users WHERE user_id = $1`, userID).Scan(&v)
	if err == sql.ErrNoRows {
		return 0, ErrUserNotFound
	}
	return v, err
}

// GetStatusAndTokenVersion returns both the approval status and token version
// in a single round-trip, for validation paths that need both.
func GetStatusAndTokenVersion(userID string) (status string, tokenVersion int, err error) {
	err = DB.QueryRow(`SELECT status, token_version FROM users WHERE user_id = $1`, userID).Scan(&status, &tokenVersion)
	if err == sql.ErrNoRows {
		return "", 0, ErrUserNotFound
	}
	return status, tokenVersion, err
}

// sessionStateTTL is how long GetStatusAndTokenVersionCached trusts a lookup.
// Every authenticated request checks the account's status and token version,
// and a page load makes several requests at once, so the answer is cached
// briefly rather than read from Postgres each time. Writes on this replica
// drop the entry immediately; a revocation made on another replica takes
// effect here within this window.
const sessionStateTTL = 5 * time.Second

type sessionState struct {
	status       string
	tokenVersion int
	expires      time.Time
}

var (
	sessionStateMu    sync.Mutex
	sessionStateCache = map[string]sessionState{}
)

// GetStatusAndTokenVersionCached is GetStatusAndTokenVersion behind a short
// per-replica cache, for the per-request session check. Only successful
// lookups are cached: a missing account or a failed query is asked again.
func GetStatusAndTokenVersionCached(userID string) (string, int, error) {
	now := time.Now()
	sessionStateMu.Lock()
	if e, ok := sessionStateCache[userID]; ok && now.Before(e.expires) {
		sessionStateMu.Unlock()
		return e.status, e.tokenVersion, nil
	}
	sessionStateMu.Unlock()

	status, tv, err := GetStatusAndTokenVersion(userID)
	if err != nil {
		return status, tv, err
	}
	sessionStateMu.Lock()
	if len(sessionStateCache) >= 10_000 {
		for k, e := range sessionStateCache {
			if !now.Before(e.expires) {
				delete(sessionStateCache, k)
			}
		}
	}
	sessionStateCache[userID] = sessionState{status: status, tokenVersion: tv, expires: now.Add(sessionStateTTL)}
	sessionStateMu.Unlock()
	return status, tv, nil
}

// forgetSessionState drops userID's cached session check, so a change this
// replica makes to their status or token version applies to its next request.
func forgetSessionState(userID string) {
	sessionStateMu.Lock()
	delete(sessionStateCache, userID)
	sessionStateMu.Unlock()
}

// BumpTokenVersion increments the user's token generation counter, immediately
// invalidating every JWT issued to them before this call (all devices, the
// browser session, and any long-lived MCP tokens).
func BumpTokenVersion(userID string) error {
	defer forgetSessionState(userID)
	res, err := DB.Exec(`UPDATE users SET token_version = token_version + 1 WHERE user_id = $1`, userID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrUserNotFound
	}
	return nil
}

// ListPendingUsers returns all users whose status is "pending".
func ListPendingUsers() ([]UserRecord, error) {
	rows, err := DB.Query(`
		SELECT `+userRecordColumns+`
		FROM users
		WHERE status = $1
		ORDER BY created_at ASC
	`, UserStatusPending)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var users []UserRecord
	for rows.Next() {
		u, err := scanUserRecord(rows)
		if err != nil {
			return nil, err
		}
		users = append(users, u)
	}
	if users == nil {
		users = []UserRecord{}
	}
	return users, rows.Err()
}

// CountPendingUsers returns how many accounts are waiting for approval.
//
// Separate from ListPendingUsers because the admin badge polls this on a timer
// from wherever the admin happens to be in the app: it wants a number, not a
// list of usernames shipped around the client every minute.
func CountPendingUsers() (int, error) {
	var n int
	err := DB.QueryRow(`SELECT COUNT(*) FROM users WHERE status = $1`, UserStatusPending).Scan(&n)
	if err != nil {
		return 0, err
	}
	return n, nil
}

// GetUserByID returns a user record by user_id, or nil if not found.
func GetUserByID(userID string) (*UserRecord, error) {
	u, err := scanUserRecord(DB.QueryRow(`
		SELECT `+userRecordColumns+`
		FROM users WHERE user_id = $1
	`, userID))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &u, nil
}

// DeleteUserAccount permanently removes all data owned by userID from the
// database.  Callers are responsible for cleaning up any external resources
// (e.g. Qdrant vector embeddings) before invoking this function.
//
// Deletion order is chosen to satisfy foreign-key constraints where no
// ON DELETE CASCADE rule is present.
//
// Every statement runs in one transaction, so a failure halfway cannot leave
// the account partly erased but still usable (including the users row whose
// token_version revocation hangs off); the caller can retry.
func DeleteUserAccount(userID string) error {
	defer forgetSessionState(userID)
	tx, err := DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	// Invalidate every JWT and MCP token first, inside the same transaction.
	// The users row is about to go, so this matters only if a later statement
	// fails and rolls the delete back — in which case the account survives with
	// its sessions already revoked, which is the safe direction to fail in.
	if _, err := tx.Exec(`UPDATE users SET token_version = token_version + 1 WHERE user_id = $1`, userID); err != nil {
		return err
	}
	// Before its identities and usage go: what lets a new account of the
	// same person carry this month's AI spend and count against a sign-up
	// cap (see deleted_account_marks.go).
	if err := writeDeletedAccountMark(tx, userID); err != nil {
		return err
	}

	stmts := []string{
		// Background jobs. The per-job queues (pdf_work_queue,
		// zotero_import_queue, refimport_queue, refimport_entries) cascade from
		// here, so nothing is left to import into the account after it is gone.
		`DELETE FROM jobs WHERE user_id = $1`,
		// Work queued on the user's behalf, keyed by user id with no FK.
		`DELETE FROM pending_uploads WHERE user_id = $1`,
		`DELETE FROM storage_reservations WHERE user_id = $1`,
		`DELETE FROM enrichment_queue WHERE user_id = $1`,
		`DELETE FROM discovery_ranking_queue WHERE user_id = $1`,
		// Discovery state: the cached insight and the user's accept/reject
		// history. Left behind, a re-joining user would inherit old feedback.
		`DELETE FROM discovery_feedback WHERE user_id = $1`,
		`DELETE FROM discovery_insights WHERE user_id = $1`,
		`DELETE FROM discovery_visits WHERE user_id = $1`,
		`DELETE FROM discovery_excluded_collections WHERE user_id = $1`,
		`DELETE FROM discovery_lane_items WHERE user_id = $1`,
		`DELETE FROM discovery_lane_refresh WHERE user_id = $1`,
		// Followed authors; their cached works cascade.
		`DELETE FROM followed_authors WHERE user_id = $1`,
		// Topic watches (their matches cascade), suggested queries, the
		// per-collection vectors and similarities, and the digest's memory.
		`DELETE FROM discovery_watches WHERE user_id = $1`,
		`DELETE FROM discovery_watch_suggestions WHERE user_id = $1`,
		`DELETE FROM watchlist_visits WHERE user_id = $1`,
		`DELETE FROM discovery_collection_centres WHERE user_id = $1`,
		`DELETE FROM discovery_similarity WHERE user_id = $1`,
		`DELETE FROM discovery_digest_items WHERE user_id = $1`,
		`DELETE FROM library_pick_impressions WHERE user_id = $1`,
		// Read-later marks on papers in collections owned by others. These do
		// not cascade from the user's own documents, only from the shared ones.
		`DELETE FROM shared_read_later WHERE user_id = $1`,
		// Activity this user generated inside other people's collections, and
		// share links they minted (links in their own collections cascade).
		`DELETE FROM collection_activity WHERE user_id = $1`,
		`DELETE FROM collection_share_links WHERE created_by = $1`,
		`DELETE FROM conversation_share_links WHERE created_by = $1`,
		// Citation backfill audit rows naming this user.
		`DELETE FROM citation_backfill_changes WHERE user_id = $1`,
		// Usage and quality metrics are aggregate operational data, so they are
		// kept, but detached from the account: a re-joining user must not be
		// attributed their predecessor's usage. ai_usage_events reads '' as
		// "system / unattributed".
		`UPDATE ai_usage_events SET charged_user_id = '' WHERE charged_user_id = $1`,
		`UPDATE rag_query_metrics SET user_id = NULL, conversation_id = NULL WHERE user_id = $1`,
		// Conversations reference only user_email, no FK cascade.
		`DELETE FROM conversations WHERE user_email = $1`,
		// Remove membership in collections owned by others.
		`DELETE FROM collection_members WHERE user_id = $1`,
		`DELETE FROM collection_member_removals WHERE user_id = $1`,
		// Tags cascade to document_tags.
		`DELETE FROM tags WHERE user_id = $1`,
		// Documents cascade to document_citations, citing_papers,
		// document_notes and highlights.
		`DELETE FROM documents WHERE user_id = $1`,
		// Collections cascade to collection_share_links, collection_members,
		// and collection_activity.
		`DELETE FROM collections WHERE owner_id = $1`,
		// Sidebar folders group collections and are never shared.
		`DELETE FROM collection_folders WHERE owner_id = $1`,
		// User preferences, including profile and onboarding_completed — so a
		// returning user is onboarded afresh.
		`DELETE FROM user_preferences WHERE user_id = $1`,
		// Browser-extension keys. Deleted explicitly as well as by their ON
		// DELETE CASCADE, because these are the rows that authenticate.
		`DELETE FROM extension_tokens WHERE user_id = $1`,
		// Connected MCP apps (their refresh tokens cascade), likewise.
		`DELETE FROM mcp_oauth_grants WHERE user_id = $1`,
		`DELETE FROM mcp_oauth_requests WHERE user_id = $1`,
		// Direct notifications and the per-day activity history. Left behind,
		// a re-joining user would inherit their predecessor's inbox and
		// retention curve.
		`DELETE FROM user_notifications WHERE user_id = $1`,
		`DELETE FROM email_outbox WHERE user_id = $1`,
		`DELETE FROM user_activity_days WHERE user_id = $1`,
		// User record itself.
		`DELETE FROM legal_acceptances WHERE user_id = $1`,
		`DELETE FROM users WHERE user_id = $1`,
	}
	for _, q := range stmts {
		if _, err := tx.Exec(q, userID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ApproveUser sets the status of the given user to "approved". It also
// reverses an earlier rejection or suspension.
func ApproveUser(userID string) error {
	defer forgetSessionState(userID)
	// A waiting account whose arrival is already recorded but has no
	// allowance (it queued before allowances were set) gets its source's
	// allowance on approval, so approving it never makes it unlimited. One
	// whose arrival is not recorded yet gets it from SetSignupSource.
	res, err := DB.Exec(`
		UPDATE users SET status = $1, approved_at = COALESCE(approved_at, NOW()),
			rejected_at = NULL, suspended_at = NULL, deny_reason = '',
			monthly_ai_credits = CASE
				WHEN status = 'pending' AND monthly_ai_credits IS NULL AND signup_source IN ('invite', 'share') THEN $4
				WHEN status = 'pending' AND monthly_ai_credits IS NULL AND signup_source NOT IN ('', 'admin') THEN $3
				ELSE monthly_ai_credits END
		WHERE user_id = $2
	`, UserStatusApproved, userID, SignupAICredits("queue"), SignupAICredits("invite"))
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}
