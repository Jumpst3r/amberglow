package middleware

import (
	"os"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jumpst3r/amberglow/backend/db"
)

// ADMIN_EMAILS admins are resolved from the identity rows on each check:
// the address must be verified and reported at a sign-in within the session
// lifetime, and the account stops being an admin once the identity goes.
func TestAdminEmailsResolveFromCurrentIdentities(t *testing.T) {
	dsn := os.Getenv("TEST_POSTGRES_URL")
	if dsn == "" {
		t.Skip("TEST_POSTGRES_URL not set; skipping database integration test")
	}
	if db.DB == nil {
		if err := db.Connect(dsn); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_ = db.DB.Close()
			db.DB = nil
		})
	}
	t.Setenv(AdminEmailsEnv, "chief@lab.example")
	t.Setenv(AdminUsersEnv, "")
	fresh, stale := "u_admin-fresh-"+uuid.NewString()[:8], "u_admin-stale-"+uuid.NewString()[:8]
	cleanup := func() {
		db.DB.Exec(`DELETE FROM users WHERE user_id IN ($1, $2)`, fresh, stale)
	}
	cleanup()
	t.Cleanup(cleanup)
	t.Cleanup(ForgetAdminLookups)
	for _, u := range []struct{ id, subject string }{{fresh, uuid.NewString()}, {stale, uuid.NewString()}} {
		if ok, err := db.CreateUserWithIdentity(u.id, u.id, "", true, db.Identity{Provider: "google", Subject: u.subject, Login: u.id, Email: "chief@lab.example", EmailVerified: true}); err != nil || !ok {
			t.Fatalf("creating %s: %v %v", u.id, ok, err)
		}
	}
	// The stale account last signed in, with that address, long ago.
	if _, err := db.DB.Exec(`UPDATE user_identities SET last_login_at = NOW() - INTERVAL '400 days' WHERE user_id = $1`, stale); err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB.Exec(`UPDATE user_identities SET last_login_at = NOW() WHERE user_id = $1`, fresh); err != nil {
		t.Fatal(err)
	}
	ForgetAdminLookups()

	if got := ResolveRole(fresh); got != "admin" {
		t.Errorf("account signed in with the listed address: %q, want admin", got)
	}
	if got := ResolveRole(stale); got != "user" {
		t.Errorf("account whose address dates from a sign-in long ago: %q, want user", got)
	}

	// Its identity gone, the account is no longer an admin.
	if _, err := db.DB.Exec(`DELETE FROM user_identities WHERE user_id = $1`, fresh); err != nil {
		t.Fatal(err)
	}
	ForgetAdmin(fresh)
	if got := ResolveRole(fresh); got != "user" {
		t.Errorf("after its identity was removed: %q, want user", got)
	}
}

// A sign-in's grant lasts only until the lookups can see the account.
func TestBriefAdminGrantEnds(t *testing.T) {
	t.Setenv(AdminUsersEnv, "")
	t.Setenv(AdminEmailsEnv, "")
	id := "brief-" + uuid.NewString()
	GrantAdminBriefly(id)
	if ResolveRole(id) != "admin" {
		t.Fatal("a brief grant did not make the account an admin")
	}
	grantedMu.Lock()
	briefly[id] = time.Now().Add(-time.Second)
	grantedMu.Unlock()
	if got := ResolveRole(id); got != "user" {
		t.Errorf("after the brief grant ran out: %q, want user", got)
	}
	GrantAdminBriefly(id)
	ForgetAdmin(id)
	if got := ResolveRole(id); got != "user" {
		t.Errorf("after ForgetAdmin: %q, want user", got)
	}
}
