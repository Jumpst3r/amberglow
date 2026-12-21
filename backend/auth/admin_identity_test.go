package auth

import (
	"slices"
	"strings"
	"testing"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/middleware"
)

// A provider login that is a reserved account key ("owner" is exempt from
// the storage limit, "system" is the usage ledger's row) gets an opaque key.
func TestReservedLoginGetsAnOpaqueKey(t *testing.T) {
	e := newFlowEnv(t)
	for i, login := range []string{"owner", "System", "ADMIN", "root", "unattributed", "u_abcdef"} {
		code := "reserved" + login
		e.github.identities[code] = &ProviderIdentity{Provider: "github", Subject: unique("res"), Login: login}
		b := newBrowser()
		e.signIn(b, "github", code, "")
		got := e.me(b)
		if got == "" {
			t.Fatalf("%d: %q not signed in", i, login)
		}
		e.track(got)
		if strings.EqualFold(got, login) || !strings.HasPrefix(got, "u_") || got == login {
			t.Errorf("login %q got account key %q; want an opaque one", login, got)
		}
	}
	if ok, err := db.CreateUserWithIdentity("Owner", "x", "", true, db.Identity{Provider: "github", Subject: unique("o")}); ok || err != db.ErrReservedUserID {
		t.Errorf("CreateUserWithIdentity(Owner) = %v, %v; want ErrReservedUserID", ok, err)
	}
}

// An ADMIN_USERS entry that is an account key names the account holding it.
// When no account holds it, a newcomer whose login matches does not get it,
// and so does not become an admin.
func TestAdminUsersKeyIsNotHandedToANewLogin(t *testing.T) {
	e := newFlowEnv(t)
	login := unique("Boss")
	t.Setenv("ADMIN_USERS", "someone-else, "+strings.ToLower(login))
	e.github.identities["boss"] = &ProviderIdentity{Provider: "github", Subject: unique("b"), Login: login}
	b := newBrowser()
	e.signIn(b, "github", "boss", "")
	got := e.me(b)
	e.track(got)
	if got == "" || strings.EqualFold(got, login) {
		t.Fatalf("newcomer with listed login got key %q; want an opaque one", got)
	}
	if middleware.ResolveRole(got) == "admin" {
		t.Error("newcomer with a listed login became an admin")
	}
}

// provider:subject in ADMIN_USERS makes whichever account that identity signs
// in to an admin, by its immutable id: not another account with the same
// login.
func TestAdminByProviderSubject(t *testing.T) {
	e := newFlowEnv(t)
	subject := unique("9")
	t.Setenv("ADMIN_USERS", "github:"+subject)

	// An existing account holding the identity, resolved through the
	// database (no grant).
	holder := unique("holder")
	if ok, err := db.CreateUserWithIdentity(holder, holder, "", true, db.Identity{Provider: "github", Subject: subject, Login: holder}); err != nil || !ok {
		t.Fatalf("creating holder: %v %v", ok, err)
	}
	e.track(holder)
	if got := middleware.ResolveRole(holder); got != "admin" {
		t.Errorf("ResolveRole(holder) = %q; want admin", got)
	}
	if !slices.Contains(middleware.AdminUsernames(), holder) {
		t.Errorf("AdminUsernames() = %v; want it to include %q", middleware.AdminUsernames(), holder)
	}

	// Someone with the same login but another GitHub account is not.
	e.github.identities["imposter"] = &ProviderIdentity{Provider: "github", Subject: unique("8"), Login: holder}
	b := newBrowser()
	e.signIn(b, "github", "imposter", "")
	imp := e.me(b)
	e.track(imp)
	if imp == "" || imp == holder {
		t.Fatalf("imposter signed in to %q", imp)
	}
	if middleware.ResolveRole(imp) == "admin" {
		t.Error("an account with the admin's login but another subject is an admin")
	}
}

// A new account for an ADMIN_USERS identity is an admin from its first
// sign-in.
func TestNewAccountForAdminIdentity(t *testing.T) {
	e := newFlowEnv(t)
	subject := unique("7")
	t.Setenv("ADMIN_USERS", "github:"+subject)
	e.github.identities["a"] = &ProviderIdentity{Provider: "github", Subject: subject, Login: unique("chief")}
	b := newBrowser()
	e.signIn(b, "github", "a", "")
	got := e.me(b)
	e.track(got)
	if got == "" || middleware.ResolveRole(got) != "admin" {
		t.Errorf("admin identity's new account %q has role %q; want admin", got, middleware.ResolveRole(got))
	}
	// Without the sign-in's brief grant, the identity row still makes it one.
	middleware.ForgetAdmin(got)
	if middleware.ResolveRole(got) != "admin" {
		t.Errorf("admin identity's account %q is not an admin once the sign-in's grant is gone", got)
	}
}

// One address creates at most SIGNUP_DAILY_LIMIT_PER_IP new accounts a day;
// past that new accounts are refused, while existing ones still sign in.
func TestSignupsPerAddressAreCapped(t *testing.T) {
	e := newFlowEnv(t)
	if _, err := db.DB.Exec(`DELETE FROM signup_addresses`); err != nil {
		t.Fatal(err)
	}
	t.Setenv(SignupPerIPEnv, "2")
	var made []string
	for i := 0; i < 2; i++ {
		code := "cap" + string(rune('a'+i))
		e.github.identities[code] = &ProviderIdentity{Provider: "github", Subject: unique("cap"), Login: unique("cap")}
		b := newBrowser()
		e.signIn(b, "github", code, "")
		got := e.me(b)
		if got == "" {
			t.Fatalf("sign-up %d refused", i+1)
		}
		e.track(got)
		made = append(made, got)
	}
	e.github.identities["capc"] = &ProviderIdentity{Provider: "github", Subject: unique("cap"), Login: unique("cap")}
	b := newBrowser()
	dest := e.signIn(b, "github", "capc", "")
	if got := e.me(b); got != "" {
		e.track(got)
		t.Fatalf("third sign-up from the address got account %q", got)
	}
	if dest.Path != "/login" || dest.Query().Get("error") != "signup_limited" {
		t.Errorf("refused sign-up redirected to %s; want /login?error=signup_limited", dest)
	}
	// The first account still signs in.
	b2 := newBrowser()
	e.signIn(b2, "github", "capa", "")
	if got := e.me(b2); got != made[0] {
		t.Errorf("existing account signed in as %q; want %q", got, made[0])
	}
	// An admin's own sign-in is not held back.
	sub := unique("capadmin")
	t.Setenv("ADMIN_USERS", "github:"+sub)
	e.github.identities["capadmin"] = &ProviderIdentity{Provider: "github", Subject: sub, Login: unique("cap")}
	b3 := newBrowser()
	e.signIn(b3, "github", "capadmin", "")
	got := e.me(b3)
	if got == "" {
		t.Fatal("admin's sign-up refused by the address cap")
	}
	e.track(got)
}
