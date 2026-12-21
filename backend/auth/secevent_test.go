package auth

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logsafe"
	"github.com/Jumpst3r/amberglow/backend/secevent"
)

// eventsFor returns the account's security events, oldest first, as
// "type:outcome[:provider]".
func eventsFor(t *testing.T, userID string) []string {
	t.Helper()
	rows, _, err := db.ListSecurityEvents(logsafe.User(userID), 100, 0)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]string, 0, len(rows))
	for i := len(rows) - 1; i >= 0; i-- {
		r := rows[i]
		s := r.Event + ":" + r.Outcome
		if r.Provider != "" {
			s += ":" + r.Provider
		}
		if r.Reason != "" {
			s += ":" + r.Reason
		}
		out = append(out, s)
	}
	return out
}

// Every step of an account's sign-in history lands in the security event
// log under the account's reference, never its key.
func TestAccountLifecycleIsRecorded(t *testing.T) {
	e := newFlowEnv(t)
	login := unique("secev")
	e.github.identities["gh"] = &ProviderIdentity{Provider: "github", Subject: unique("8"), Login: login, Email: login + "@example.com", EmailVerified: true}
	gEmail := unique("secevg") + "@gmail.com"
	e.google.identities["g"] = &ProviderIdentity{Provider: "google", Subject: unique("g"), Login: gEmail, Email: gEmail, EmailVerified: true}

	b := newBrowser()
	e.signIn(b, "github", "gh", "")
	userID := e.me(b)
	if userID == "" {
		t.Fatal("not signed in")
	}
	e.track(userID)
	t.Cleanup(func() {
		_, _ = db.DB.Exec(`DELETE FROM security_events WHERE subject_ref = $1`, logsafe.User(userID))
	})

	// A link callback in a browser without the flow cookie is refused and
	// recorded against the account that started it.
	state := mustState(t, e.do(b, http.MethodGet, "/api/auth/google/login?link=1"))
	saved := b.cookies[flowCookie]
	delete(b.cookies, flowCookie)
	e.do(b, http.MethodGet, "/api/auth/google/callback?code=g&state="+url.QueryEscape(state))
	b.cookies[flowCookie] = saved

	e.signIn(b, "google", "g", "link=1")
	if w := e.do(b, http.MethodDelete, "/api/auth/identities/github"); w.Code != http.StatusNoContent {
		t.Fatalf("unlink: %d", w.Code)
	}
	if w := e.do(b, http.MethodPost, "/api/auth/revoke-tokens"); w.Code != http.StatusOK {
		t.Fatalf("revoke: %d %s", w.Code, w.Body.String())
	}
	// Revoking signed this browser out; sign in again, then out.
	e.signIn(b, "google", "g", "")
	e.do(b, http.MethodPost, "/api/auth/logout")
	// A sign-out from a browser with no session is not an event.
	e.do(newBrowser(), http.MethodPost, "/api/auth/logout")

	want := []string{
		secevent.SignIn + ":success:github",
		secevent.IdentityLinked + ":failure:google:browser_mismatch",
		secevent.IdentityLinked + ":success:google",
		secevent.IdentityRemoved + ":success:github",
		secevent.SessionsRevoked + ":success",
		secevent.SignIn + ":success:google",
		secevent.SignOut + ":success",
	}
	if got := eventsFor(t, userID); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("events:\n  %s\nwant:\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}

	var leaked int
	if err := db.DB.QueryRow(`SELECT COUNT(*) FROM security_events WHERE subject_ref = $1 OR actor_ref = $1 OR detail::text LIKE '%' || $1 || '%'`, userID).Scan(&leaked); err != nil {
		t.Fatal(err)
	}
	if leaked != 0 {
		t.Errorf("%d event(s) carry the raw account key", leaked)
	}
}
