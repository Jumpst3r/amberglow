package db

import (
	"time"

	"github.com/lib/pq"
)

// UserOverviewRow is one account in the admin user list, with the usage
// figures the list shows beside it, computed in one query.
type UserOverviewRow struct {
	UserRecord
	Documents       int   `json:"documents"`
	Conversations   int   `json:"conversations"`
	Tokens4w        int64 `json:"tokens_4w"`
	CostMicros4w    int64 `json:"cost_micros_4w"`
	StorageBytes    int64 `json:"storage_bytes"`
	ActiveDays30    int   `json:"active_days_30"`
	TokensThisMonth int64 `json:"tokens_this_month"`
	// ConsentOutstanding is true for a new account that has not yet accepted
	// the deployment's legal documents, and ConsentAcceptedAt when it did. The
	// admin handler fills both from the consent gate (ext.Consent), where the
	// deployment has one; without one nothing is ever outstanding.
	ConsentOutstanding bool       `json:"consent_outstanding"`
	ConsentAcceptedAt  *time.Time `json:"consent_accepted_at"`
}

// userRecordColumnsU is userRecordColumns qualified with the "u" alias.
const userRecordColumnsU = `u.user_id, u.username, u.status, COALESCE(u.created_at, NOW()), u.approved_at, u.rejected_at,
	u.suspended_at, u.last_seen_at, u.deny_reason, u.display_name, u.email, u.avatar_url, u.provider_created_at,
	u.signup_source, u.signup_invite_label, u.storage_limit_bytes, u.monthly_token_limit,
	COALESCE((SELECT array_agg(i.provider ORDER BY i.created_at) FROM user_identities i
	          WHERE i.user_id = u.user_id), '{}')`

// UsersOverviewPage is a page of the list plus the total it was cut from.
type UsersOverviewPage struct {
	Users []UserOverviewRow `json:"users"`
	Total int               `json:"total"`
	// Defaults the per-account limits fall back to, so the list can show
	// usage against the effective limit.
	DefaultStorageLimitBytes int64 `json:"default_storage_limit_bytes"`
	DefaultMonthlyTokenLimit int64 `json:"default_monthly_token_limit"`
}

// ListUsersOverview returns accounts newest-signup first, with per-account
// usage. limit <= 0 returns everyone (the console filters and sorts on the
// client; paging is there for deployments where that stops being cheap).
func ListUsersOverview(limit, offset int) (*UsersOverviewPage, error) {
	page := &UsersOverviewPage{
		Users:                    []UserOverviewRow{},
		DefaultStorageLimitBytes: StorageLimitBytes(),
		DefaultMonthlyTokenLimit: DefaultMonthlyTokenLimit(),
	}
	if err := DB.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&page.Total); err != nil {
		return nil, err
	}
	var lim any
	if limit > 0 {
		lim = limit
	}
	if offset < 0 {
		offset = 0
	}
	rows, err := DB.Query(`
		WITH d AS (
			SELECT user_id,
				COUNT(*) FILTER (WHERE deleted_at IS NULL) AS docs,
				COALESCE(SUM(file_size_bytes), 0) AS bytes
			FROM documents GROUP BY user_id
		), c AS (
			SELECT user_email AS user_id, COUNT(*) AS convs FROM conversations GROUP BY user_email
		), t AS (
			SELECT charged_user_id AS user_id,
				SUM(total_tokens) FILTER (WHERE created_at >= NOW() - INTERVAL '28 days') AS tokens,
				SUM(estimated_cost_micros) FILTER (WHERE created_at >= NOW() - INTERVAL '28 days') AS cost,
				SUM(total_tokens) FILTER (WHERE created_at >= date_trunc('month', NOW())) AS month_tokens
			FROM ai_usage_events
			WHERE created_at >= LEAST(NOW() - INTERVAL '28 days', date_trunc('month', NOW()))
			GROUP BY charged_user_id
		), a AS (
			SELECT user_id, COUNT(*) AS days FROM user_activity_days
			WHERE day > CURRENT_DATE - 30 GROUP BY user_id
		)
		SELECT `+userRecordColumnsU+`,
			COALESCE(d.docs, 0), COALESCE(c.convs, 0), COALESCE(t.tokens, 0), COALESCE(t.cost, 0),
			COALESCE(d.bytes, 0), COALESCE(a.days, 0), COALESCE(t.month_tokens, 0)
		FROM users u
		LEFT JOIN d ON d.user_id = u.user_id
		LEFT JOIN c ON c.user_id = u.user_id
		LEFT JOIN t ON t.user_id = u.user_id
		LEFT JOIN a ON a.user_id = u.user_id
		ORDER BY u.created_at DESC NULLS LAST, u.user_id
		LIMIT $1 OFFSET $2
	`, lim, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var r UserOverviewRow
		u := &r.UserRecord
		if err := rows.Scan(&u.UserID, &u.Username, &u.Status, &u.CreatedAt, &u.ApprovedAt, &u.RejectedAt,
			&u.SuspendedAt, &u.LastSeenAt, &u.DenyReason, &u.DisplayName, &u.Email, &u.AvatarURL, &u.ProviderCreatedAt,
			&u.SignupSource, &u.SignupInviteLabel, &u.StorageLimitBytes, &u.MonthlyTokenLimit, pq.Array(&u.Providers),
			&r.Documents, &r.Conversations, &r.Tokens4w, &r.CostMicros4w, &r.StorageBytes, &r.ActiveDays30, &r.TokensThisMonth); err != nil {
			return nil, err
		}
		if u.Providers == nil {
			u.Providers = []string{}
		}
		page.Users = append(page.Users, r)
	}
	return page, rows.Err()
}

// AdminUserDetail is everything the user drawer shows.
type AdminUserDetail struct {
	User            UserRecord          `json:"user"`
	Storage         *UserStorage        `json:"storage"`
	TokenBudget     TokenBudget         `json:"token_budget"`
	Collections     int                 `json:"collections"`
	SharedWithThem  int                 `json:"shared_with_them"`
	ExtensionTokens []ExtensionTokenRow `json:"extension_tokens"`
	BibFeeds        int                 `json:"bib_feeds"`
	Conversations   []AdminConvRow      `json:"recent_conversations"`
	FailedJobs      []AdminJobRow       `json:"failed_jobs"`
	WeeklyUsage     []AdminWeekUsage    `json:"weekly_usage"`
	ActivityDays    []string            `json:"activity_days"`
	Actions         []AuditEntry        `json:"actions"`
}

// ExtensionTokenRow is a browser-extension key, without the secret.
type ExtensionTokenRow struct {
	Name       string     `json:"name"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
}

// AdminConvRow is a recent conversation as the drawer lists it: how it went,
// never what was asked or answered.
type AdminConvRow struct {
	ID            string    `json:"id"`
	Error         string    `json:"error,omitempty"`
	CreatedAt     time.Time `json:"created_at"`
	DurationMs    int       `json:"duration_ms"`
	Feedback      string    `json:"feedback,omitempty"`
	CitationsKept *int      `json:"citations_kept,omitempty"`
}

// AdminJobRow is a failed background job.
type AdminJobRow struct {
	ID        string    `json:"id"`
	Type      string    `json:"type"`
	Error     string    `json:"error"`
	UpdatedAt time.Time `json:"updated_at"`
}

// AdminWeekUsage is one week of AI usage for one account.
type AdminWeekUsage struct {
	Week       string `json:"week"`
	Tokens     int64  `json:"tokens"`
	CostMicros int64  `json:"cost_micros"`
	Events     int    `json:"events"`
}

// GetAdminUserDetail gathers the drawer's data. Returns (nil, nil) for an
// unknown account.
func GetAdminUserDetail(userID string) (*AdminUserDetail, error) {
	u, err := GetUserByID(userID)
	if err != nil || u == nil {
		return nil, err
	}
	d := &AdminUserDetail{User: *u, ExtensionTokens: []ExtensionTokenRow{}, Conversations: []AdminConvRow{},
		FailedJobs: []AdminJobRow{}, WeeklyUsage: []AdminWeekUsage{}, ActivityDays: []string{}}
	if d.Storage, err = GetUserStorage(userID); err != nil {
		return nil, err
	}
	forgetUserLimits(userID)
	if d.TokenBudget, err = GetTokenBudget(userID); err != nil {
		return nil, err
	}
	if err := DB.QueryRow(`
		SELECT (SELECT COUNT(*) FROM collections WHERE owner_id = $1),
			(SELECT COUNT(*) FROM collection_members WHERE user_id = $1),
			(SELECT COUNT(*) FROM bib_feeds WHERE user_id = $1)
	`, userID).Scan(&d.Collections, &d.SharedWithThem, &d.BibFeeds); err != nil {
		return nil, err
	}

	rows, err := DB.Query(`SELECT COALESCE(name, ''), created_at, last_used_at FROM extension_tokens WHERE user_id = $1 ORDER BY created_at DESC`, userID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var t ExtensionTokenRow
		if err := rows.Scan(&t.Name, &t.CreatedAt, &t.LastUsedAt); err != nil {
			rows.Close()
			return nil, err
		}
		d.ExtensionTokens = append(d.ExtensionTokens, t)
	}
	rows.Close()

	rows, err = DB.Query(`
		SELECT id::text, COALESCE(error, ''), COALESCE(created_at, NOW()), COALESCE(duration_ms, 0), feedback_score,
			(stats->>'citations_kept')::int
		FROM conversations WHERE user_email = $1 ORDER BY created_at DESC LIMIT 15
	`, userID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var c AdminConvRow
		if err := rows.Scan(&c.ID, &c.Error, &c.CreatedAt, &c.DurationMs, &c.Feedback, &c.CitationsKept); err != nil {
			rows.Close()
			return nil, err
		}
		d.Conversations = append(d.Conversations, c)
	}
	rows.Close()

	rows, err = DB.Query(`
		SELECT id::text, type, COALESCE(NULLIF(error_detail, ''), error_message, ''), updated_at FROM jobs
		WHERE user_id = $1 AND status = 'failed' ORDER BY updated_at DESC LIMIT 15
	`, userID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var j AdminJobRow
		if err := rows.Scan(&j.ID, &j.Type, &j.Error, &j.UpdatedAt); err != nil {
			rows.Close()
			return nil, err
		}
		d.FailedJobs = append(d.FailedJobs, j)
	}
	rows.Close()

	rows, err = DB.Query(`
		SELECT to_char(w, 'YYYY-MM-DD'), COALESCE(SUM(e.total_tokens), 0), COALESCE(SUM(e.estimated_cost_micros), 0), COUNT(e.id)
		FROM generate_series(date_trunc('week', NOW()) - INTERVAL '11 weeks', date_trunc('week', NOW()), INTERVAL '1 week') w
		LEFT JOIN ai_usage_events e ON e.charged_user_id = $1 AND date_trunc('week', e.created_at) = w
		GROUP BY w ORDER BY w
	`, userID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var w AdminWeekUsage
		if err := rows.Scan(&w.Week, &w.Tokens, &w.CostMicros, &w.Events); err != nil {
			rows.Close()
			return nil, err
		}
		d.WeeklyUsage = append(d.WeeklyUsage, w)
	}
	rows.Close()

	rows, err = DB.Query(`SELECT to_char(day, 'YYYY-MM-DD') FROM user_activity_days WHERE user_id = $1 AND day > CURRENT_DATE - 90 ORDER BY day`, userID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var day string
		if err := rows.Scan(&day); err != nil {
			rows.Close()
			return nil, err
		}
		d.ActivityDays = append(d.ActivityDays, day)
	}
	rows.Close()

	if d.Actions, _, err = ListAdminActions(userID, 20, 0); err != nil {
		return nil, err
	}
	return d, nil
}
