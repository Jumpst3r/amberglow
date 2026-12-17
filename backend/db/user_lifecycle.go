package db

import (
	"context"
	"errors"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"strings"
	"sync"
	"time"

	"github.com/lib/pq"
)

// UserRecord is one account as the admin console sees it.
type UserRecord struct {
	UserID      string     `json:"user_id"`
	Username    string     `json:"username"`
	Status      string     `json:"status"`
	CreatedAt   time.Time  `json:"created_at"`
	ApprovedAt  *time.Time `json:"approved_at,omitempty"`
	RejectedAt  *time.Time `json:"rejected_at,omitempty"`
	SuspendedAt *time.Time `json:"suspended_at,omitempty"`
	// LastSeenAt is the last sign-in or authenticated request, to within
	// lastSeenThrottle.
	LastSeenAt  *time.Time `json:"last_seen_at,omitempty"`
	DenyReason  string     `json:"deny_reason,omitempty"`
	DisplayName string     `json:"display_name,omitempty"`
	// Email is the account's notification address: a verified address of one
	// of its sign-in methods, or "" when none is known.
	Email             string     `json:"email,omitempty"`
	AvatarURL         string     `json:"avatar_url,omitempty"`
	ProviderCreatedAt *time.Time `json:"provider_created_at,omitempty"`
	SignupSource      string     `json:"signup_source,omitempty"`
	SignupInviteLabel string     `json:"signup_invite_label,omitempty"`
	StorageLimitBytes *int64     `json:"storage_limit_bytes,omitempty"`
	MonthlyAICredits  *int64     `json:"monthly_ai_credits,omitempty"`
	// Providers lists the sign-in methods linked to the account. Empty for an
	// account from before identities existed that has not signed in since.
	Providers []string `json:"providers"`
}

const userRecordColumns = `user_id, username, status, COALESCE(created_at, NOW()), approved_at, rejected_at,
	suspended_at, last_seen_at, deny_reason, display_name, email, avatar_url, provider_created_at,
	signup_source, signup_invite_label, storage_limit_bytes, monthly_ai_credits,
	COALESCE((SELECT array_agg(i.provider ORDER BY i.created_at) FROM user_identities i
	          WHERE i.user_id = users.user_id), '{}')`

func scanUserRecord(row interface{ Scan(...any) error }) (UserRecord, error) {
	var u UserRecord
	err := row.Scan(&u.UserID, &u.Username, &u.Status, &u.CreatedAt, &u.ApprovedAt, &u.RejectedAt,
		&u.SuspendedAt, &u.LastSeenAt, &u.DenyReason, &u.DisplayName, &u.Email, &u.AvatarURL, &u.ProviderCreatedAt,
		&u.SignupSource, &u.SignupInviteLabel, &u.StorageLimitBytes, &u.MonthlyAICredits, pq.Array(&u.Providers))
	if u.Providers == nil {
		u.Providers = []string{}
	}
	return u, err
}

// SignInProfile is what the identity provider says about an account at
// sign-in. Stored so the approval queue can show more than a login. The email
// address is not part of it: users.email is the notification address, which
// RecordIdentitySignIn fills from verified addresses only and the person can
// change, so a sign-in must not overwrite it.
type SignInProfile struct {
	DisplayName       string
	AvatarURL         string
	ProviderCreatedAt *time.Time
}

// RecordSignIn refreshes the stored profile and stamps last_seen_at. Called
// on every sign-in, whatever the status; an approved account also records the
// day as active.
func RecordSignIn(userID string, p SignInProfile, approved bool) error {
	lastSeenMu.Lock()
	lastSeenWritten[userID] = time.Now()
	lastSeenMu.Unlock()
	_, err := DB.Exec(`
		UPDATE users SET last_seen_at = NOW(), display_name = $2,
			avatar_url = CASE WHEN $3 <> '' THEN $3 ELSE avatar_url END,
			provider_created_at = COALESCE($4, provider_created_at)
		WHERE user_id = $1
	`, userID, p.DisplayName, p.AvatarURL, p.ProviderCreatedAt)
	if err != nil {
		return err
	}
	if approved {
		_, err = DB.Exec(`INSERT INTO user_activity_days (user_id, day) VALUES ($1, CURRENT_DATE) ON CONFLICT DO NOTHING`, userID)
	}
	return err
}

// SetSignupSource records how a freshly created account arrived, and gives it
// the monthly AI allowance for accounts that arrive that way (SignupAICredits)
// unless it already has one. Written only once: a later sign-in through an
// invite does not rewrite history.
func SetSignupSource(userID, source, inviteLabel string) error {
	_, err := DB.Exec(`
		UPDATE users SET signup_source = $2, signup_invite_label = $3,
			monthly_ai_credits = COALESCE(monthly_ai_credits, $4)
		WHERE user_id = $1 AND signup_source = ''
	`, userID, source, inviteLabel, SignupAICredits(source))
	forgetUserLimits(userID)
	return err
}

// ErrNotPending is returned by RejectUser when the account is not waiting for
// approval: denying answers a signup request. Use SuspendUser for an account
// that is already in use.
var ErrNotPending = errors.New("user is not pending approval")

// ErrNotApproved is returned by SuspendUser for an account that is not
// currently approved.
var ErrNotApproved = errors.New("user is not approved")

// ErrNotSuspended is returned by UnsuspendUser for an account that is not
// suspended.
var ErrNotSuspended = errors.New("user is not suspended")

// MaxDenyReasonLen bounds the note shown on the "not approved" screen.
const MaxDenyReasonLen = 500

// transition moves userID from one status to another with a conditional
// update, so two decisions racing each other cannot both land. It returns
// ErrUserNotFound, or wrongState when the account is in another status.
func transition(userID, from, to, setClause string, wrongState error, args ...any) error {
	defer forgetSessionState(userID)
	params := append([]any{to, userID, from}, args...)
	res, err := DB.Exec(`UPDATE users SET status = $1`+setClause+` WHERE user_id = $2 AND status = $3`, params...)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		return nil
	}
	if _, err := GetUserStatus(userID); err != nil {
		return err
	}
	return wrongState
}

// ReturnToWaiting puts an account that was just approved back in the
// approval queue, as if it had never been let in.
func ReturnToWaiting(userID string) error {
	return transition(userID, UserStatusApproved, UserStatusPending, ", approved_at = NULL", ErrNotPending)
}

// RejectUser turns down a pending signup request, optionally with a reason
// the person will see. Returns ErrUserNotFound or ErrNotPending otherwise.
func RejectUser(userID, reason string) error {
	reason = strings.TrimSpace(reason)
	if len(reason) > MaxDenyReasonLen {
		reason = reason[:MaxDenyReasonLen]
	}
	return transition(userID, UserStatusPending, UserStatusRejected,
		`, rejected_at = NOW(), deny_reason = $4`, ErrNotPending, reason)
}

// SuspendUser switches off an approved account. Its data stays; every request
// it makes is refused (ApprovedRequired) until UnsuspendUser.
func SuspendUser(userID string) error {
	return transition(userID, UserStatusApproved, UserStatusSuspended, `, suspended_at = NOW()`, ErrNotApproved)
}

// UnsuspendUser returns a suspended account to approved.
func UnsuspendUser(userID string) error {
	return transition(userID, UserStatusSuspended, UserStatusApproved, `, suspended_at = NULL`, ErrNotSuspended)
}

// UserLimits are per-account overrides. Nil means the deployment default.
type UserLimits struct {
	StorageLimitBytes *int64 `json:"storage_limit_bytes"`
	MonthlyAICredits  *int64 `json:"monthly_ai_credits"`
}

// SetUserLimits replaces both overrides.
func SetUserLimits(userID string, l UserLimits) error {
	res, err := DB.Exec(`UPDATE users SET storage_limit_bytes = $2, monthly_ai_credits = $3 WHERE user_id = $1`,
		userID, l.StorageLimitBytes, l.MonthlyAICredits)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrUserNotFound
	}
	forgetUserLimits(userID)
	return nil
}

// lastSeenThrottle is how stale last_seen_at may get for an active user. The
// admin list buckets activity by days, so one write per user every few
// minutes is plenty.
const lastSeenThrottle = 5 * time.Minute

var (
	lastSeenMu      sync.Mutex
	lastSeenWritten = map[string]time.Time{}
)

// shouldTouchLastSeen reports whether userID is due for a write at now, and
// records the attempt if so. This is the per-replica gate; the UPDATE itself
// is also conditional on the stored value, so several replicas together still
// write about once per window.
func shouldTouchLastSeen(userID string, now time.Time) bool {
	lastSeenMu.Lock()
	defer lastSeenMu.Unlock()
	if t, ok := lastSeenWritten[userID]; ok && now.Sub(t) < lastSeenThrottle {
		return false
	}
	if len(lastSeenWritten) >= 10_000 {
		for k, t := range lastSeenWritten {
			if now.Sub(t) >= lastSeenThrottle {
				delete(lastSeenWritten, k)
			}
		}
	}
	lastSeenWritten[userID] = now
	return true
}

// TouchUserLastSeen records that an approved account is using the app: it
// bumps last_seen_at and marks today active. Cheap on every request — gated
// per replica, conditional in the database, and run off the request
// goroutine. Failures are dropped; the next window retries.
func TouchUserLastSeen(userID string) {
	if userID == "" || DB == nil || !shouldTouchLastSeen(userID, time.Now()) {
		return
	}
	go func() {
		defer logging.Recover(context.Background(), "db.TouchUserLastSeen")
		_, _ = DB.Exec(`
			UPDATE users SET last_seen_at = NOW()
			WHERE user_id = $1 AND (last_seen_at IS NULL OR last_seen_at < NOW() - INTERVAL '5 minutes')
		`, userID)
		_, _ = DB.Exec(`INSERT INTO user_activity_days (user_id, day) VALUES ($1, CURRENT_DATE) ON CONFLICT DO NOTHING`, userID)
	}()
}
