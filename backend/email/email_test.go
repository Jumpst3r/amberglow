package email

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Jumpst3r/amberglow/backend/db"
)

func fakeLookup(users ...*db.UserRecord) userLookup {
	return func(id string) (*db.UserRecord, error) {
		for _, u := range users {
			if u.UserID == id {
				return u, nil
			}
		}
		return nil, nil
	}
}

func TestRender(t *testing.T) {
	withLegalPages(t)
	admin := &db.UserRecord{UserID: "boss", Username: "boss", Status: db.UserStatusApproved}
	applicant := &db.UserRecord{UserID: "u_1", Username: "ada", DisplayName: "Ada <Lovelace>",
		Email: "ada@example.test", Status: db.UserStatusPending, Providers: []string{"google"}}
	lookup := fakeLookup(admin, applicant)

	m, err := render(db.OutboxEmail{UserID: "boss", To: "boss@x", Kind: db.NotifySignupWaiting,
		Detail: []byte(`{"user_id":"u_1"}`)}, "https://app.example", lookup)
	if err != nil {
		t.Fatal(err)
	}
	if m.Subject != "New sign-up waiting for approval: \u201cAda <Lovelace>\u201d" ||
		!strings.Contains(m.Text, "Email: ada@example.test") ||
		!strings.Contains(m.Text, "https://app.example/console/users") {
		t.Errorf("signup email = %+v", m)
	}
	if strings.Contains(m.HTML, "Ada <Lovelace>") || !strings.Contains(m.HTML, "Ada &lt;Lovelace&gt;") {
		t.Error("HTML body does not escape the applicant's name")
	}

	m, err = render(db.OutboxEmail{UserID: "boss", To: "boss@x", Kind: db.NotifySignupOverdue,
		Detail: []byte(`{"user_id":"u_1","minutes":30}`)}, "", lookup)
	if err != nil || !strings.HasPrefix(m.Subject, "Sign-up waiting over 30 minutes") || strings.Contains(m.Text, "http") {
		t.Errorf("overdue email = %+v, %v (no link without FRONTEND_URL)", m, err)
	}

	// Handled since it was queued: dropped, not sent.
	applicant.Status = db.UserStatusApproved
	if _, err := render(db.OutboxEmail{UserID: "boss", Kind: db.NotifySignupWaiting,
		Detail: []byte(`{"user_id":"u_1"}`)}, "", lookup); !errors.Is(err, errSkip) {
		t.Errorf("signup alert for an approved user: err = %v; want errSkip", err)
	}

	// Let in straight away: the admins hear who, and how they got in.
	applicant.SignupSource, applicant.SignupInviteLabel = "invite", "Reading group"
	m, err = render(db.OutboxEmail{UserID: "boss", To: "boss@x", Kind: db.NotifySignupJoined,
		Detail: []byte(`{"user_id":"u_1"}`)}, "https://app.example", lookup)
	if err != nil || m.Subject != "New account: \u201cAda <Lovelace>\u201d" ||
		!strings.Contains(m.Text, "created an account through the invite link \u201cReading group\u201d.") ||
		!strings.Contains(m.Text, "https://app.example/console/users?user=u_1") {
		t.Errorf("joined email = %+v, %v", m, err)
	}
	applicant.SignupSource, applicant.SignupInviteLabel = "open", ""
	if m, err = render(db.OutboxEmail{UserID: "boss", To: "boss@x", Kind: db.NotifySignupJoined,
		Detail: []byte(`{"user_id":"u_1"}`)}, "", lookup); err != nil || !strings.Contains(m.Text, "\u201cAda <Lovelace>\u201d created an account.") {
		t.Errorf("joined email, open sign-up = %+v, %v", m, err)
	}
	if _, err := render(db.OutboxEmail{UserID: "boss", Kind: db.NotifySignupJoined,
		Detail: []byte(`{"user_id":"gone"}`)}, "", lookup); !errors.Is(err, errSkip) {
		t.Errorf("joined email for a deleted account: err = %v; want errSkip", err)
	}

	m, err = render(db.OutboxEmail{UserID: "u_1", To: "ada@example.test", Kind: db.NotifyAccountApproved},
		"https://app.example", lookup)
	if err != nil || !strings.Contains(m.Subject, "account is ready") || !strings.Contains(m.Text, "https://app.example/library") {
		t.Errorf("approval email = %+v, %v", m, err)
	}
	// Every email ends with the legal links, in both parts.
	for _, u := range []string{"https://app.example/terms", "https://app.example/privacy"} {
		if !strings.Contains(m.Text, u) || !strings.Contains(m.HTML, `href="`+u+`"`) {
			t.Errorf("approval email lacks %s", u)
		}
	}

	m, err = render(db.OutboxEmail{UserID: "u_1", To: "ada@example.test", Kind: db.NotifyAICreditsWarning,
		Detail: []byte(`{"used_credits":850,"limit_credits":1000,"resets_at":"2026-12-01T00:00:00Z"}`)}, "", lookup)
	if err != nil || !strings.Contains(m.Text, "85% of this month's AI credits (850 of 1,000)") ||
		!strings.Contains(m.Text, "1 December 2026") {
		t.Errorf("credits email = %+v, %v", m, err)
	}
	// One queued before credits replaced tokens still renders.
	m, err = render(db.OutboxEmail{UserID: "u_1", To: "ada@example.test", Kind: db.NotifyAICreditsWarning,
		Detail: []byte(`{"used_tokens":850000,"limit_tokens":1000000}`)}, "", lookup)
	if err != nil || !strings.Contains(m.Text, "You have used most of this month's AI credits.") {
		t.Errorf("legacy credits email = %+v, %v", m, err)
	}

	if _, err := render(db.OutboxEmail{UserID: "gone", Kind: db.NotifyAccountApproved}, "", lookup); !errors.Is(err, errSkip) {
		t.Errorf("email to a deleted account: err = %v; want errSkip", err)
	}
}

func TestBackoff(t *testing.T) {
	if backoff(1) != time.Minute || backoff(3) != 4*time.Minute || backoff(40) != maxBackoff {
		t.Errorf("backoff = %v %v %v", backoff(1), backoff(3), backoff(40))
	}
}

func TestAppURLFromEnv(t *testing.T) {
	for in, want := range map[string]string{
		"https://app.example/": "https://app.example",
		"/":                    "",
		"":                     "",
		"javascript:alert(1)":  "",
	} {
		t.Setenv("FRONTEND_URL", in)
		if got := appURLFromEnv(); got != want {
			t.Errorf("FRONTEND_URL %q: got %q, want %q", in, got, want)
		}
	}
}

type fakeSender struct {
	sent []Message
	err  error
}

func (f *fakeSender) Send(_ context.Context, m Message) error {
	if f.err != nil {
		return f.err
	}
	f.sent = append(f.sent, m)
	return nil
}

func requireDB(t *testing.T) {
	t.Helper()
	dsn := os.Getenv("TEST_POSTGRES_URL")
	if dsn == "" {
		t.Skip("TEST_POSTGRES_URL not set; skipping database integration test")
	}
	if db.DB == nil {
		if err := db.Connect(dsn); err != nil {
			t.Fatal(err)
		}
	}
}

func outboxState(t *testing.T, userID string) (attempts int, sent, failed bool, lastError string) {
	t.Helper()
	err := db.DB.QueryRow(`SELECT attempts, sent_at IS NOT NULL, failed_at IS NOT NULL, last_error
		FROM email_outbox WHERE user_id = $1`, userID).Scan(&attempts, &sent, &failed, &lastError)
	if err != nil {
		t.Fatal(err)
	}
	return
}

// Approving a pending account emails them, end to end through the outbox; a
// transient failure is retried and a refusal is given up on.
func TestWorkerSendsApproval(t *testing.T) {
	requireDB(t)
	// Serialised with the db package's outbox test, which claims any due row.
	release, err := db.HoldOutboxTestLock(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(release)
	const user = "email-worker@example.test"
	cleanup := func() {
		_, _ = db.DB.Exec(`DELETE FROM email_outbox WHERE user_id = $1`, user)
		_, _ = db.DB.Exec(`DELETE FROM user_notifications WHERE user_id = $1`, user)
		_, _ = db.DB.Exec(`DELETE FROM users WHERE user_id = $1`, user)
	}
	cleanup()
	t.Cleanup(cleanup)
	if _, _, err := db.UpsertUser(user, "worker", false); err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB.Exec(`UPDATE users SET email = 'w@example.test', email_verified = TRUE WHERE user_id = $1`, user); err != nil {
		t.Fatal(err)
	}
	if err := db.ApproveUser(user); err != nil {
		t.Fatal(err)
	}
	if err := db.NotifyUser(user, db.NotifyAccountApproved, nil); err != nil {
		t.Fatal(err)
	}

	f := &fakeSender{err: &SendError{Status: 503}}
	w := &worker{sender: f, appURL: "https://app.example", lookup: db.GetUserByID}
	w.drain(context.Background())
	if attempts, sent, failed, lastErr := outboxState(t, user); attempts != 1 || sent || failed || lastErr == "" {
		t.Fatalf("after a 503: attempts=%d sent=%v failed=%v err=%q; want a scheduled retry", attempts, sent, failed, lastErr)
	}

	// Bring the retry forward and let it through.
	if _, err := db.DB.Exec(`UPDATE email_outbox SET next_attempt_at = NOW() WHERE user_id = $1`, user); err != nil {
		t.Fatal(err)
	}
	f.err = nil
	w.drain(context.Background())
	if _, sent, _, _ := outboxState(t, user); !sent {
		t.Fatal("approval email not marked sent")
	}
	var mine []Message
	for _, m := range f.sent {
		if m.To == "w@example.test" {
			mine = append(mine, m)
		}
	}
	if len(mine) != 1 || !strings.Contains(mine[0].Subject, "account is ready") {
		t.Fatalf("sent = %+v; want one approval email", mine)
	}

	// A refused message is not retried.
	if _, err := db.DB.Exec(`DELETE FROM email_outbox WHERE user_id = $1`, user); err != nil {
		t.Fatal(err)
	}
	if err := db.NotifyUser(user, db.NotifyAccountApproved, nil); err != nil {
		t.Fatal(err)
	}
	f.err = &SendError{Status: 400, Permanent: true}
	w.drain(context.Background())
	if _, sent, failed, _ := outboxState(t, user); sent || !failed {
		t.Errorf("refused email: sent=%v failed=%v; want failed", sent, failed)
	}
}

func TestNoLegalLinksWithoutLegalPages(t *testing.T) {
	if got := legalLinks("https://app.example"); len(got) != 0 {
		t.Errorf("legal links without LegalPages = %v", got)
	}
}
