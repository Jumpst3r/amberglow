package auth

// Sign-in flow tests for the signup modes of a multi-user install.

import (
	"encoding/json"
	"net/http"
	"net/url"
	"testing"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/ext"
	"github.com/Jumpst3r/amberglow/backend/signup"
)

// signupMode switches a signup policy on for one test.
func signupMode(t *testing.T, mode signup.Mode) {
	t.Helper()
	prev := ext.Signup
	ext.Signup = signup.Policy{Mode: mode}
	t.Cleanup(func() { ext.Signup = prev })
}

func TestApprovalNewAccountWaitsForApproval(t *testing.T) {
	e := newFlowEnv(t)
	signupMode(t, signup.Approval)
	sub := unique("g")
	email := sub + "@example.com"
	e.google.identities["c1"] = &ProviderIdentity{Provider: "google", Subject: sub, Login: email, Name: "Jane Doe", Email: email, EmailVerified: true}

	b := newBrowser()
	dest := e.signIn(b, "google", "c1", "redirect=/library")
	userID := e.me(b)
	if userID == "" {
		t.Fatalf("not signed in after the callback; redirected to %s", dest)
	}
	e.track(userID)
	if dest.Path != "/" {
		t.Errorf("pending account redirected to %s; want the root (pending screen)", dest)
	}
	u, _ := db.GetUserByID(userID)
	if u == nil || u.Status != db.UserStatusPending || u.SignupSource != "queue" {
		t.Errorf("user = %+v; want pending, signup source queue", u)
	}
}

func TestApprovalInviteLetsNewAccountIn(t *testing.T) {
	e := newFlowEnv(t)
	signupMode(t, signup.Approval)
	inv, err := db.CreateInviteLink(db.NewInviteLink{Label: unique("inv")})
	if err != nil {
		t.Fatal(err)
	}
	sub := unique("g")
	email := sub + "@example.com"
	e.google.identities["c1"] = &ProviderIdentity{Provider: "google", Subject: sub, Login: email, Name: "Invited", Email: email, EmailVerified: true}

	b := newBrowser()
	e.signIn(b, "google", "c1", "invite="+url.QueryEscape(inv.Token))
	userID := e.me(b)
	if userID == "" {
		t.Fatal("not signed in after the callback")
	}
	e.track(userID)
	u, _ := db.GetUserByID(userID)
	if u == nil || u.Status != db.UserStatusApproved || u.SignupSource != "invite" {
		t.Errorf("user = %+v; want approved through the invite", u)
	}
}

func TestApprovalInviteStatus(t *testing.T) {
	e := newFlowEnv(t)
	signupMode(t, signup.Approval)
	status := func(token string) string {
		t.Helper()
		w := e.do(newBrowser(), http.MethodGet, "/api/auth/invite-status?invite="+url.QueryEscape(token))
		if w.Code != http.StatusOK {
			t.Fatalf("invite-status = %d", w.Code)
		}
		var body struct{ Status string }
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		return body.Status
	}

	live, err := db.CreateInviteLink(db.NewInviteLink{Label: unique("live")})
	if err != nil {
		t.Fatal(err)
	}
	dead, err := db.CreateInviteLink(db.NewInviteLink{Label: unique("dead")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.RevokeInviteLink(dead.ID); err != nil {
		t.Fatal(err)
	}

	if got := status(live.Token); got != "live" {
		t.Errorf("live invite: status %q, want live", got)
	}
	if got := status(dead.Token); got != "expired" {
		t.Errorf("revoked invite: status %q, want expired", got)
	}
	if got := status("no-such-token"); got != "none" {
		t.Errorf("unknown token: status %q, want none", got)
	}
	if got := status(""); got != "none" {
		t.Errorf("empty token: status %q, want none", got)
	}
}

func TestInviteModeTurnsAwayUninvited(t *testing.T) {
	e := newFlowEnv(t)
	signupMode(t, signup.Invite)
	sub := unique("g")
	email := sub + "@example.com"
	e.google.identities["c1"] = &ProviderIdentity{Provider: "google", Subject: sub, Login: email, Name: "Uninvited", Email: email, EmailVerified: true}

	b := newBrowser()
	e.signIn(b, "google", "c1", "")
	userID := e.me(b)
	if userID == "" {
		t.Fatal("not signed in after the callback")
	}
	e.track(userID)
	u, _ := db.GetUserByID(userID)
	if u == nil || u.Status != db.UserStatusRejected {
		t.Errorf("user = %+v; want rejected (invite-only)", u)
	}
}
