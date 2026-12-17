package signup

import (
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/Jumpst3r/amberglow/backend/db"
)

func requireDB(t *testing.T) {
	t.Helper()
	dsn := os.Getenv("TEST_POSTGRES_URL")
	if dsn == "" {
		t.Skip("TEST_POSTGRES_URL not set; skipping database integration test")
	}
	if db.DB == nil {
		if err := db.Connect(dsn); err != nil {
			t.Fatalf("connecting to the test database: %v", err)
		}
	}
}

// signUp creates an account as a sign-in would, and returns its status.
func signUp(t *testing.T, p Policy, id string) string {
	t.Helper()
	ok, err := db.CreateUserWithIdentity(id, id, "", p.AutoApprove(id, ""), db.Identity{Provider: "github", Subject: id, Login: id})
	if err != nil || !ok {
		t.Fatalf("creating %s: ok=%v err=%v", id, ok, err)
	}
	status, err := p.AfterSignIn(id, "", true)
	if err != nil {
		t.Fatal(err)
	}
	return status
}

// notices lists the sign-up notifications admin has about userID.
func notices(t *testing.T, admin, userID string) []string {
	t.Helper()
	rows, err := db.DB.Query(`SELECT kind FROM user_notifications
		WHERE user_id = $1 AND detail->>'user_id' = $2 ORDER BY id`, admin, userID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			t.Fatal(err)
		}
		out = append(out, k)
	}
	return out
}

// Every new account tells the admins once: in already, or waiting.
func TestNewAccountsNotifyAdmins(t *testing.T) {
	requireDB(t)
	run := fmt.Sprintf("n%d", time.Now().UnixNano())
	admin := run + "-admin"
	t.Setenv("ADMIN_USERS", admin)

	open := run + "-open"
	if got := signUp(t, Policy{Mode: Open}, open); got != db.UserStatusApproved {
		t.Fatalf("open sign-up = %s", got)
	}
	if got := notices(t, admin, open); len(got) != 1 || got[0] != db.NotifySignupJoined {
		t.Errorf("open sign-up notices = %v, want [%s]", got, db.NotifySignupJoined)
	}
	// Signing in again is not news.
	if _, err := (Policy{Mode: Open}).AfterSignIn(open, "", false); err != nil {
		t.Fatal(err)
	}
	if got := notices(t, admin, open); len(got) != 1 {
		t.Errorf("after a second sign-in, notices = %v", got)
	}

	queued := run + "-queued"
	if got := signUp(t, Policy{Mode: Approval}, queued); got != db.UserStatusPending {
		t.Fatalf("approval sign-up = %s", got)
	}
	if got := notices(t, admin, queued); len(got) != 1 || got[0] != db.NotifySignupWaiting {
		t.Errorf("queued sign-up notices = %v, want [%s]", got, db.NotifySignupWaiting)
	}

	// An admin signing up tells nobody.
	if got := signUp(t, Policy{Mode: Approval}, admin); got != db.UserStatusApproved {
		t.Fatalf("admin sign-up = %s", got)
	}
	if got := notices(t, admin, admin); len(got) != 0 {
		t.Errorf("admin's own sign-up notices = %v, want none", got)
	}
}

// Sign-ins racing for a single-use invite each found it live; only one use
// is counted, and the others wait in the queue instead.
func TestRacingSignInsSpendASingleUseInviteOnce(t *testing.T) {
	requireDB(t)
	one := 1
	inv, err := db.CreateInviteLink(db.NewInviteLink{Label: "race", MaxUses: &one})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = db.DB.Exec(`DELETE FROM invite_links WHERE id = $1`, inv.ID) })
	p := Policy{Mode: Approval}
	run := fmt.Sprintf("invrace%d", time.Now().UnixNano())
	ids := []string{run + "-a", run + "-b", run + "-c"}
	// Each is created approved: the link was live when each started.
	for _, id := range ids {
		if !p.AutoApprove(id, inv.Token) {
			t.Fatal("a live invite did not auto-approve")
		}
		if ok, err := db.CreateUserWithIdentity(id, id, "", true, db.Identity{Provider: "github", Subject: id, Login: id}); err != nil || !ok {
			t.Fatalf("creating %s: ok=%v err=%v", id, ok, err)
		}
	}
	approved := 0
	for _, id := range ids {
		status, err := p.AfterSignIn(id, inv.Token, true)
		if err != nil {
			t.Fatal(err)
		}
		var source string
		if err := db.DB.QueryRow(`SELECT signup_source FROM users WHERE user_id = $1`, id).Scan(&source); err != nil {
			t.Fatal(err)
		}
		switch status {
		case db.UserStatusApproved:
			approved++
			if source != "invite" {
				t.Errorf("%s: approved with source %q, want invite", id, source)
			}
		case db.UserStatusPending:
			if source != "queue" {
				t.Errorf("%s: waiting with source %q, want queue", id, source)
			}
		default:
			t.Errorf("%s: status %s", id, status)
		}
	}
	if approved != 1 {
		t.Fatalf("%d accounts got in on a single-use invite, want 1", approved)
	}
}
