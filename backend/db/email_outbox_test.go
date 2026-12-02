package db

import (
	"context"
	"testing"
	"time"
)

func outboxFor(t *testing.T, userID string) []OutboxEmail {
	t.Helper()
	rows, err := DB.Query(`
		SELECT id, user_id, to_address, kind, detail, created_at, attempts
		FROM email_outbox WHERE user_id = $1 ORDER BY id`, userID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []OutboxEmail
	for rows.Next() {
		var e OutboxEmail
		if err := rows.Scan(&e.ID, &e.UserID, &e.To, &e.Kind, &e.Detail, &e.CreatedAt, &e.Attempts); err != nil {
			t.Fatal(err)
		}
		out = append(out, e)
	}
	return out
}

func setTestEmail(t *testing.T, userID, email string, verified, optIn bool) {
	t.Helper()
	if _, err := DB.Exec(`UPDATE users SET email = $2, email_verified = $3, notify_email_opt_in = $4 WHERE user_id = $1`,
		userID, email, verified, optIn); err != nil {
		t.Fatal(err)
	}
}

// The approval email answers the person's own request and goes to any
// verified address; other notifications need the opt-in; an unverified or
// missing address gets nothing.
func TestNotifyUserQueuesEmail(t *testing.T) {
	requireTestDB(t)
	const user = "outbox-user@example.test"
	cleanupUser(t, user)
	if _, _, err := UpsertUser(user, user, false); err != nil {
		t.Fatal(err)
	}

	// No address yet: the in-app notification still lands, no email.
	if err := NotifyUser(user, NotifyAccountApproved, nil); err != nil {
		t.Fatal(err)
	}
	if got := outboxFor(t, user); len(got) != 0 {
		t.Fatalf("queued %d emails with no address; want 0", len(got))
	}

	setTestEmail(t, user, "person@example.test", false, true)
	if err := NotifyUser(user, NotifyAccountApproved, nil); err != nil {
		t.Fatal(err)
	}
	if got := outboxFor(t, user); len(got) != 0 {
		t.Fatalf("queued %d emails to an unverified address; want 0", len(got))
	}

	setTestEmail(t, user, "person@example.test", true, false)
	woke := 0
	OnEmailQueued = func() { woke++ }
	t.Cleanup(func() { OnEmailQueued = nil })
	if err := NotifyUser(user, NotifyAccountApproved, map[string]any{"k": "v"}); err != nil {
		t.Fatal(err)
	}
	if err := NotifyUser(user, NotifyTokenBudgetWarning, nil); err != nil {
		t.Fatal(err)
	}
	got := outboxFor(t, user)
	if len(got) != 1 || got[0].Kind != NotifyAccountApproved || got[0].To != "person@example.test" {
		t.Fatalf("outbox = %+v; want only the approval email (budget warning needs opt-in)", got)
	}
	if woke != 1 {
		t.Errorf("OnEmailQueued called %d times; want 1", woke)
	}

	setTestEmail(t, user, "person@example.test", true, true)
	if err := NotifyUser(user, NotifyTokenBudgetWarning, nil); err != nil {
		t.Fatal(err)
	}
	if got := outboxFor(t, user); len(got) != 2 {
		t.Fatalf("outbox has %d emails after opting in; want 2", len(got))
	}

	if n, err := CountDirectNotificationsSince(user, time.Time{}); err != nil || n != 5 {
		t.Errorf("in-app notifications = %d, %v; want all 5 regardless of email", n, err)
	}
}

// A claimed email is hidden for the lease, a retry brings it back when due,
// and sent or failed emails are never claimed again.
func TestEmailOutboxLifecycle(t *testing.T) {
	requireTestDB(t)
	release, err := HoldOutboxTestLock(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(release)
	const user = "outbox-lifecycle@example.test"
	cleanupUser(t, user)
	if _, _, err := UpsertUser(user, user, false); err != nil {
		t.Fatal(err)
	}
	setTestEmail(t, user, "life@example.test", true, false)
	if err := NotifyUser(user, NotifyAccountApproved, nil); err != nil {
		t.Fatal(err)
	}
	id := outboxFor(t, user)[0].ID

	claimMine := func() *OutboxEmail {
		t.Helper()
		batch, err := ClaimDueEmails(100, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		for i := range batch {
			if batch[i].ID == id {
				return &batch[i]
			}
		}
		return nil
	}

	e := claimMine()
	if e == nil || e.Attempts != 1 {
		t.Fatalf("first claim = %+v; want the email with 1 attempt", e)
	}
	if again := claimMine(); again != nil {
		t.Fatal("claimed again within the lease")
	}

	if err := RetryEmailAfter(id, 0, "temporary"); err != nil {
		t.Fatal(err)
	}
	if e = claimMine(); e == nil || e.Attempts != 2 {
		t.Fatalf("claim after retry = %+v; want the email with 2 attempts", e)
	}

	if err := MarkEmailSent(id); err != nil {
		t.Fatal(err)
	}
	if _, err := DB.Exec(`UPDATE email_outbox SET next_attempt_at = NOW() - interval '1 hour' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if claimMine() != nil {
		t.Fatal("claimed a sent email")
	}

	if _, err := DB.Exec(`UPDATE email_outbox SET created_at = NOW() - interval '40 days' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := PruneEmailOutbox(30 * 24 * time.Hour); err != nil {
		t.Fatal(err)
	}
	if got := outboxFor(t, user); len(got) != 0 {
		t.Errorf("old sent email not pruned: %+v", got)
	}
}

// Admin signup alerts and the approval email fall back to a verified sign-in
// address when the account has no notification address; opt-in kinds do not.
func TestQueueEmailFallsBackToVerifiedIdentity(t *testing.T) {
	requireTestDB(t)
	const user = "outbox-fallback@example.test"
	cleanupUser(t, user)
	t.Cleanup(func() { _, _ = DB.Exec(`DELETE FROM user_identities WHERE user_id = $1`, user) })
	if _, _, err := UpsertUser(user, user, true); err != nil {
		t.Fatal(err)
	}
	if err := LinkIdentity(user, Identity{Provider: ProviderGitHub, Subject: "outbox-fallback-1", Login: "fb", Email: "Unverified@Example.test"}); err != nil {
		t.Fatal(err)
	}
	if err := NotifyUser(user, NotifySignupWaiting, map[string]any{"user_id": "someone"}); err != nil {
		t.Fatal(err)
	}
	if got := outboxFor(t, user); len(got) != 0 {
		t.Fatalf("queued %d emails to an unverified identity address; want 0", len(got))
	}

	if _, err := DB.Exec(`UPDATE user_identities SET email_verified = TRUE WHERE user_id = $1`, user); err != nil {
		t.Fatal(err)
	}
	if err := NotifyUser(user, NotifySignupWaiting, map[string]any{"user_id": "someone"}); err != nil {
		t.Fatal(err)
	}
	if err := NotifyUser(user, NotifyTokenBudgetWarning, nil); err != nil {
		t.Fatal(err)
	}
	got := outboxFor(t, user)
	if len(got) != 1 || got[0].Kind != NotifySignupWaiting || got[0].To != "unverified@example.test" {
		t.Fatalf("outbox = %+v; want only the signup alert, to the identity address", got)
	}

	// A notification address, when set, wins over the identity's.
	setTestEmail(t, user, "chosen@example.test", true, false)
	if err := NotifyUser(user, NotifySignupWaiting, map[string]any{"user_id": "someone"}); err != nil {
		t.Fatal(err)
	}
	if got := outboxFor(t, user); len(got) != 2 || got[1].To != "chosen@example.test" {
		t.Fatalf("outbox = %+v; want the second alert to the notification address", got)
	}
}

func TestEmptyUserIDRefused(t *testing.T) {
	requireTestDB(t)
	if _, _, err := UpsertUser("", "nobody", false); err != ErrEmptyUserID {
		t.Errorf("UpsertUser(\"\") err = %v; want ErrEmptyUserID", err)
	}
	if _, err := CreateUserWithIdentity("", "nobody", "", false, Identity{Provider: ProviderGoogle, Subject: "empty-id"}); err != ErrEmptyUserID {
		t.Errorf("CreateUserWithIdentity(\"\") err = %v; want ErrEmptyUserID", err)
	}
	if _, err := DB.Exec(`INSERT INTO users (user_id) VALUES ('')`); err == nil {
		_, _ = DB.Exec(`DELETE FROM users WHERE user_id = ''`)
		t.Error("inserting an empty user_id succeeded; want the check constraint to refuse it")
	}
}
