package db

import (
	"context"
	"errors"
	"testing"
	"time"
)

// The per-request touch must write once per window, not once per request: a
// page load fires a burst of authenticated calls.
func TestShouldTouchLastSeenThrottles(t *testing.T) {
	const user = "throttle-user@example.test"
	lastSeenMu.Lock()
	delete(lastSeenWritten, user)
	lastSeenMu.Unlock()

	now := time.Now()
	if !shouldTouchLastSeen(user, now) {
		t.Fatal("first touch: want a write")
	}
	if shouldTouchLastSeen(user, now.Add(time.Second)) {
		t.Error("touch inside the window: want no write")
	}
	if !shouldTouchLastSeen(user, now.Add(lastSeenThrottle)) {
		t.Error("touch after the window: want a write")
	}
}

func cleanupUser(t *testing.T, ids ...string) {
	t.Helper()
	f := func() {
		for _, id := range ids {
			for _, q := range []string{
				`DELETE FROM user_notifications WHERE user_id = $1`,
				`DELETE FROM email_outbox WHERE user_id = $1`,
				`DELETE FROM user_activity_days WHERE user_id = $1`,
				`DELETE FROM admin_audit WHERE target = $1`,
				`DELETE FROM users WHERE user_id = $1`,
			} {
				_, _ = DB.Exec(q, id)
			}
		}
	}
	f()
	t.Cleanup(f)
}

// Denying answers a signup request: pending only, sticks across sign-ins,
// reversible by approving. Suspension is the equivalent for approved accounts.
func TestUserLifecycle(t *testing.T) {
	requireTestDB(t)
	const user = "lifecycle-user@example.test"
	cleanupUser(t, user)

	if err := RejectUser(user, ""); !errors.Is(err, ErrUserNotFound) {
		t.Fatalf("unknown user: got %v, want ErrUserNotFound", err)
	}
	status, created, err := UpsertUser(user, user, false)
	if err != nil || !created || status != UserStatusPending {
		t.Fatalf("first upsert: %q %v %v", status, created, err)
	}
	if err := RejectUser(user, "  not a researcher  "); err != nil {
		t.Fatalf("reject pending: %v", err)
	}
	status, created, err = UpsertUser(user, user, false)
	if err != nil || created || status != UserStatusRejected {
		t.Fatalf("after re-login: %q %v %v", status, created, err)
	}
	rec, err := GetUserByID(user)
	if err != nil || rec == nil || rec.RejectedAt == nil || rec.DenyReason != "not a researcher" {
		t.Fatalf("rejected record: %+v, %v", rec, err)
	}
	if err := SuspendUser(user); !errors.Is(err, ErrNotApproved) {
		t.Fatalf("suspend rejected: got %v, want ErrNotApproved", err)
	}
	if err := ApproveUser(user); err != nil {
		t.Fatal(err)
	}
	rec, _ = GetUserByID(user)
	if rec.Status != UserStatusApproved || rec.RejectedAt != nil || rec.DenyReason != "" || rec.ApprovedAt == nil {
		t.Fatalf("after approve: %+v", rec)
	}
	if err := RejectUser(user, ""); !errors.Is(err, ErrNotPending) {
		t.Fatalf("reject approved: got %v, want ErrNotPending", err)
	}
	if err := SuspendUser(user); err != nil {
		t.Fatal(err)
	}
	if s, _ := GetUserStatus(user); s != UserStatusSuspended {
		t.Fatalf("after suspend: %q", s)
	}
	if err := UnsuspendUser(user); err != nil {
		t.Fatal(err)
	}
	if err := UnsuspendUser(user); !errors.Is(err, ErrNotSuspended) {
		t.Fatalf("unsuspend approved: got %v", err)
	}

	gh := time.Date(2020, 1, 2, 0, 0, 0, 0, time.UTC)
	if err := RecordSignIn(user, SignInProfile{DisplayName: "Ada", ProviderCreatedAt: &gh}, true); err != nil {
		t.Fatal(err)
	}
	if err := SetSignupSource(user, "invite", "Lab"); err != nil {
		t.Fatal(err)
	}
	if err := SetSignupSource(user, "queue", ""); err != nil {
		t.Fatal(err)
	}
	rec, _ = GetUserByID(user)
	if rec.LastSeenAt == nil || rec.DisplayName != "Ada" || rec.ProviderCreatedAt == nil || rec.SignupSource != "invite" || rec.SignupInviteLabel != "Lab" {
		t.Fatalf("profile: %+v", rec)
	}
	if n := countRows(t, `SELECT COUNT(*) FROM user_activity_days WHERE user_id = $1`, user); n != 1 {
		t.Fatalf("activity days = %d, want 1", n)
	}
}

func TestUserLimitsOverrideDefaults(t *testing.T) {
	requireTestDB(t)
	const user = "limits-user@example.test"
	cleanupUser(t, user)
	if _, _, err := UpsertUser(user, user, true); err != nil {
		t.Fatal(err)
	}
	if got := StorageLimitBytesFor(user); got != StorageLimitBytes() {
		t.Fatalf("default storage = %d", got)
	}
	storage, credits := int64(5<<20), int64(1000)
	if err := SetUserLimits(user, UserLimits{StorageLimitBytes: &storage, MonthlyAICredits: &credits}); err != nil {
		t.Fatal(err)
	}
	if got := StorageLimitBytesFor(user); got != storage {
		t.Fatalf("override storage = %d", got)
	}
	// 900,000 micros is 900 credits: 90% of the allowance.
	if _, err := DB.Exec(`INSERT INTO ai_usage_events (charged_user_id, provider, total_tokens, estimated_cost_micros) VALUES ($1, 'test', 5000000, 900000)`, user); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = DB.Exec(`DELETE FROM ai_usage_events WHERE charged_user_id = $1`, user) })
	forgetUserLimits(user)
	b, err := GetAICredits(user)
	if err != nil {
		t.Fatal(err)
	}
	if b.UsedCredits != 900 || b.LimitCredits != 1000 || !b.Warn || b.Exhausted {
		t.Fatalf("credits = %+v", b)
	}
	if got, err := AICreditLimitMicros(user); err != nil || got != 1_000_000 {
		t.Fatalf("limit micros = %d, %v", got, err)
	}
	if err := SetUserLimits("nobody@example.test", UserLimits{}); !errors.Is(err, ErrUserNotFound) {
		t.Fatalf("unknown user: %v", err)
	}
}

func TestHoldAICost(t *testing.T) {
	requireTestDB(t)
	const user = "holds-user@example.test"
	t.Cleanup(func() {
		_, _ = DB.Exec(`DELETE FROM ai_usage_events WHERE charged_user_id = $1`, user)
		_, _ = DB.Exec(`DELETE FROM ai_credit_holds WHERE user_id = $1`, user)
	})
	ctx := context.Background()
	const limit = 1_000_000
	if _, err := DB.Exec(`INSERT INTO ai_usage_events (charged_user_id, provider, estimated_cost_micros) VALUES ($1, 'test', 900000)`, user); err != nil {
		t.Fatal(err)
	}
	// Last month's use does not count.
	if _, err := DB.Exec(`INSERT INTO ai_usage_events (charged_user_id, provider, estimated_cost_micros, created_at) VALUES ($1, 'test', 900000, NOW() - INTERVAL '40 days')`, user); err != nil {
		t.Fatal(err)
	}
	first, err := HoldAICost(ctx, user, limit, 60_000, time.Minute)
	if err != nil {
		t.Fatalf("first hold: %v", err)
	}
	// 900k spent + 60k held + 60k asked passes the million.
	if _, err := HoldAICost(ctx, user, limit, 60_000, time.Minute); !errors.Is(err, ErrAICreditsExhausted) {
		t.Fatalf("second hold: %v, want ErrAICreditsExhausted", err)
	}
	if err := ReleaseAICost(first); err != nil {
		t.Fatal(err)
	}
	if _, err := HoldAICost(ctx, user, limit, 60_000, time.Minute); err != nil {
		t.Fatalf("hold after release: %v", err)
	}
	// A hold left by a call that never finished stops counting once it lapses.
	if _, err := DB.Exec(`UPDATE ai_credit_holds SET expires_at = NOW() - INTERVAL '1 second' WHERE user_id = $1`, user); err != nil {
		t.Fatal(err)
	}
	if _, err := HoldAICost(ctx, user, limit, 100_000, time.Minute); err != nil {
		t.Fatalf("hold after lapse: %v", err)
	}
	if n := countRows(t, `SELECT COUNT(*) FROM ai_credit_holds WHERE user_id = $1`, user); n != 1 {
		t.Fatalf("holds = %d, want the lapsed one swept", n)
	}
}

func TestSignupSourceSetsAICredits(t *testing.T) {
	requireTestDB(t)
	t.Setenv(SignupAICreditsEnv, "1000")
	t.Setenv(InviteSignupAICreditsEnv, "5000")
	for source, want := range map[string]*int64{"queue": int64Ptr(1000), "open": int64Ptr(1000), "invite": int64Ptr(5000), "share": int64Ptr(5000), "admin": nil} {
		user := "credits-" + source + "@example.test"
		cleanupUser(t, user)
		if _, _, err := UpsertUser(user, user, true); err != nil {
			t.Fatal(err)
		}
		if err := SetSignupSource(user, source, ""); err != nil {
			t.Fatal(err)
		}
		rec, err := GetUserByID(user)
		if err != nil {
			t.Fatal(err)
		}
		if (rec.MonthlyAICredits == nil) != (want == nil) || (want != nil && *rec.MonthlyAICredits != *want) {
			t.Errorf("%s: credits = %v, want %v", source, rec.MonthlyAICredits, want)
		}
	}
	// An account given an allowance of its own keeps it.
	const user = "credits-kept@example.test"
	cleanupUser(t, user)
	if _, _, err := UpsertUser(user, user, true); err != nil {
		t.Fatal(err)
	}
	none := int64(0)
	if err := SetUserLimits(user, UserLimits{MonthlyAICredits: &none}); err != nil {
		t.Fatal(err)
	}
	if err := SetSignupSource(user, "queue", ""); err != nil {
		t.Fatal(err)
	}
	if rec, _ := GetUserByID(user); rec == nil || rec.MonthlyAICredits == nil || *rec.MonthlyAICredits != 0 {
		t.Errorf("kept allowance = %+v", rec)
	}
}

func int64Ptr(v int64) *int64 { return &v }

func TestInviteLinks(t *testing.T) {
	requireTestDB(t)
	one := 1
	l, err := CreateInviteLink(NewInviteLink{Label: "Workshop", MaxUses: &one})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = DB.Exec(`DELETE FROM invite_links WHERE id = $1`, l.ID) })
	if LiveInvite(l.Token) == nil {
		t.Fatal("new link should be live")
	}
	if ok, err := ConsumeInvite(l.ID); err != nil || !ok {
		t.Fatalf("first use: %v %v", ok, err)
	}
	if ok, _ := ConsumeInvite(l.ID); ok {
		t.Fatal("second use of a single-use link was counted")
	}
	if LiveInvite(l.Token) != nil {
		t.Fatal("used-up link should not be live")
	}

	past := time.Now().Add(-time.Hour)
	exp, err := CreateInviteLink(NewInviteLink{Label: "Old", ExpiresAt: &past})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = DB.Exec(`DELETE FROM invite_links WHERE id = $1`, exp.ID) })
	if LiveInvite(exp.Token) != nil {
		t.Fatal("expired link should not be live")
	}
	open, _ := CreateInviteLink(NewInviteLink{Label: "Open"})
	t.Cleanup(func() { _, _ = DB.Exec(`DELETE FROM invite_links WHERE id = $1`, open.ID) })
	if _, err := RevokeInviteLink(open.ID); err != nil {
		t.Fatal(err)
	}
	if LiveInvite(open.Token) != nil {
		t.Fatal("revoked link should not be live")
	}
	if _, err := RevokeInviteLink(-1); !errors.Is(err, ErrInviteNotFound) {
		t.Fatalf("unknown invite: %v", err)
	}
}

func TestOverdueSignupsClaimedOnce(t *testing.T) {
	requireTestDB(t)
	const user = "overdue-user@example.test"
	cleanupUser(t, user)
	if _, _, err := UpsertUser(user, user, false); err != nil {
		t.Fatal(err)
	}
	if _, err := DB.Exec(`UPDATE users SET created_at = NOW() - INTERVAL '2 hours' WHERE user_id = $1`, user); err != nil {
		t.Fatal(err)
	}
	first, err := ClaimOverdueSignups(30 * time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, o := range first {
		found = found || o.UserID == user
	}
	if !found {
		t.Fatalf("overdue user not claimed: %+v", first)
	}
	again, _ := ClaimOverdueSignups(30 * time.Minute)
	for _, o := range again {
		if o.UserID == user {
			t.Fatal("claimed twice")
		}
	}
}

// The console's aggregate queries must at least run against the real schema.
func TestAdminQueriesRun(t *testing.T) {
	requireTestDB(t)
	const user = "metrics-user@example.test"
	cleanupUser(t, user)
	if _, _, err := UpsertUser(user, user, true); err != nil {
		t.Fatal(err)
	}
	if err := RecordSignIn(user, SignInProfile{}, true); err != nil {
		t.Fatal(err)
	}
	if err := RecordAdminAction("admin@example.test", "user.test", user, map[string]any{"k": 1}); err != nil {
		t.Fatal(err)
	}
	if err := NotifyUser(user, NotifyAccountApproved, nil); err != nil {
		t.Fatal(err)
	}
	if err := NotifyUserOncePerMonth(user, NotifyAICreditsWarning, nil); err != nil {
		t.Fatal(err)
	}
	if err := NotifyUserOncePerMonth(user, NotifyAICreditsWarning, nil); err != nil {
		t.Fatal(err)
	}
	if n, err := CountDirectNotificationsSince(user, time.Time{}); err != nil || n != 2 {
		t.Fatalf("direct notifications = %d, %v (want 2: approved + one budget warning)", n, err)
	}

	page, err := ListUsersOverview(0, 0)
	if err != nil {
		t.Fatalf("overview: %v", err)
	}
	if page.Total < 1 || len(page.Users) < 1 {
		t.Fatalf("overview empty: %+v", page)
	}
	if d, err := GetAdminUserDetail(user); err != nil || d == nil || len(d.WeeklyUsage) != 12 || len(d.Actions) != 1 {
		t.Fatalf("detail: %+v, %v", d, err)
	}
	if _, err := GetQueueStatuses(); err != nil {
		t.Fatalf("queues: %v", err)
	}
	if _, err := GetCostMetrics(time.Now()); err != nil {
		t.Fatalf("cost: %v", err)
	}
	if _, err := TopStorageUsers(10); err != nil {
		t.Fatalf("storage: %v", err)
	}
	if err := TakeSystemSnapshot(); err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	now := time.Now().UTC().Truncate(time.Hour)
	if err := InsertRouteMetrics([]RouteMetricsRow{{Bucket: now, Route: "/api/test", Method: "GET", Requests: 2, TotalMs: 10, LatencyHist: []int64{2, 0}}}); err != nil {
		t.Fatalf("route metrics insert: %v", err)
	}
	t.Cleanup(func() { _, _ = DB.Exec(`DELETE FROM api_request_metrics WHERE route = '/api/test'`) })
	if rows, err := ListRouteMetrics(now); err != nil || len(rows) == 0 || rows[0].LatencyHist[0] != 2 {
		t.Fatalf("route metrics: %+v %v", rows, err)
	}
	if entries, total, err := ListAdminActions(user, 10, 0); err != nil || total != 1 || len(entries) != 1 || entries[0].Actor != "admin@example.test" {
		t.Fatalf("audit: %v %d %v", entries, total, err)
	}
}
