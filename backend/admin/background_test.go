package admin

import (
	"fmt"
	"testing"
	"time"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/ext"
	"github.com/Jumpst3r/amberglow/backend/signup"
)

// An account that has waited past SignupOverdueAfter is overdue only when an
// admin reviews sign-ups: under another policy (a waitlist), nobody is told.
func TestOverdueAlertsOnlyWhenAdminsReview(t *testing.T) {
	testRouter(t)
	run := fmt.Sprintf("od%d", time.Now().UnixNano())
	admin := run + "-admin"
	t.Setenv("ADMIN_USERS", admin)
	saved := ext.Signup
	t.Cleanup(func() { ext.Signup = saved })

	waiting := run + "-waiting"
	if _, err := db.CreateUserWithIdentity(waiting, waiting, "", false, db.Identity{Provider: "github", Subject: waiting, Login: waiting}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB.Exec(`UPDATE users SET created_at = NOW() - interval '2 hours' WHERE user_id = $1`, waiting); err != nil {
		t.Fatal(err)
	}
	alerts := func() int {
		var n int
		if err := db.DB.QueryRow(`SELECT COUNT(*) FROM user_notifications
			WHERE user_id = $1 AND kind = $2 AND detail->>'user_id' = $3`, admin, db.NotifySignupOverdue, waiting).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	ext.Signup = signup.Policy{Mode: signup.Open}
	alertOverdueSignups()
	if n := alerts(); n != 0 {
		t.Fatalf("open sign-up sent %d overdue alerts, want none", n)
	}
	ext.Signup = signup.Policy{Mode: signup.Approval}
	alertOverdueSignups()
	if n := alerts(); n != 1 {
		t.Fatalf("approval mode sent %d overdue alerts, want 1", n)
	}
}
