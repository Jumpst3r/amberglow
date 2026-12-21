package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/middleware"
)

// fakeProvider signs people in as whatever identity its code names.
type fakeProvider struct {
	name       string
	identities map[string]*ProviderIdentity
	nonces     map[string]bool // issued, not yet used
}

func (f *fakeProvider) Name() string { return f.name }

func (f *fakeProvider) AuthCodeURL(state, nonce, _ string) string {
	if f.nonces == nil {
		f.nonces = map[string]bool{}
	}
	f.nonces[nonce] = true
	return "https://" + f.name + ".test/authorize?state=" + url.QueryEscape(state)
}

func (f *fakeProvider) Exchange(_ context.Context, code, nonce, verifier string) (*ProviderIdentity, error) {
	if verifier == "" {
		return nil, fmt.Errorf("no PKCE verifier carried to the callback")
	}
	if !f.nonces[nonce] {
		return nil, fmt.Errorf("nonce not carried to the callback")
	}
	ident, ok := f.identities[code]
	if !ok {
		return nil, fmt.Errorf("unknown code %q", code)
	}
	cp := *ident
	return &cp, nil
}

// keyedFakeProvider is a fakeProvider whose logins are account keys (see
// AccountKeys). An account with no identity yet is a legacy account, which
// an identity claims only when legacy ties the account to its subject; one
// keyed by the login that nothing ties is unverified.
type keyedFakeProvider struct {
	fakeProvider
	legacy map[string]string // user_id → subject
}

func (f *keyedFakeProvider) NewAccountID(ident *ProviderIdentity) string { return ident.Login }
func (f *keyedFakeProvider) Username(ident *ProviderIdentity) string     { return ident.Login }
func (f *keyedFakeProvider) CallbackAliases() []string                   { return []string{"/auth/callback"} }

func (f *keyedFakeProvider) LegacyAccount(ident *ProviderIdentity) (string, error) {
	legacy := func(userID string) (bool, error) {
		var exists bool
		err := db.DB.QueryRow(`SELECT EXISTS (SELECT 1 FROM users u WHERE u.user_id = $1
			AND NOT EXISTS (SELECT 1 FROM user_identities i WHERE i.user_id = u.user_id))`, userID).Scan(&exists)
		return exists, err
	}
	for userID, subject := range f.legacy {
		if subject != ident.Subject {
			continue
		}
		if ok, err := legacy(userID); err != nil || ok {
			return userID, err
		}
	}
	if ok, err := legacy(ident.Login); err != nil || ok {
		return "", errors.Join(err, ErrLegacyAccountUnverified)
	}
	return "", nil
}

var uniq atomic.Int64

// unique makes per-test identifiers so runs never collide in a shared DB.
func unique(prefix string) string {
	return fmt.Sprintf("%s%d%d", prefix, os.Getpid(), uniq.Add(1))
}

type flowEnv struct {
	t      *testing.T
	router *gin.Engine
	// github and google are the test providers, named after two that
	// user_identities' CHECK constraint admits; github keys accounts by login.
	github *keyedFakeProvider
	google *fakeProvider
	users  []string
}

func newFlowEnv(t *testing.T) *flowEnv {
	t.Helper()
	dsn := os.Getenv("TEST_POSTGRES_URL")
	if dsn == "" {
		t.Skip("TEST_POSTGRES_URL not set; skipping sign-in flow integration test")
	}
	if db.DB == nil {
		if err := db.Connect(dsn); err != nil {
			t.Fatalf("connecting to the test database: %v", err)
		}
	}
	// Every test signs in from the same test address: start each with a
	// fresh sign-in budget.
	if _, err := db.DB.Exec(`DELETE FROM rate_limit_buckets WHERE bucket_key LIKE 'auth.signin|%' OR bucket_key LIKE 'auth.password|%'`); err != nil {
		t.Fatalf("resetting the sign-in budget: %v", err)
	}
	t.Setenv("JWT_SECRET", "test-secret")
	t.Setenv("ADMIN_USERS", "no-such-admin")
	t.Setenv("FRONTEND_URL", "https://app.test")
	t.Setenv("COOKIE_SECURE", "false")

	env := &flowEnv{
		t:      t,
		github: &keyedFakeProvider{fakeProvider: fakeProvider{name: "github", identities: map[string]*ProviderIdentity{}}, legacy: map[string]string{}},
		google: &fakeProvider{name: "google", identities: map[string]*ProviderIdentity{}},
	}
	prev := providers
	providers = []Provider{env.google, env.github}
	t.Cleanup(func() {
		providers = prev
		for _, u := range env.users {
			_ = db.DeleteUserAccount(u)
		}
	})

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(middleware.Auth())
	RegisterRoutes(r.Group("/api"))
	env.router = r
	return env
}

func (e *flowEnv) track(userID string) { e.users = append(e.users, userID) }

// browser is a cookie jar for one simulated browser.
type browser struct {
	cookies map[string]string
}

func newBrowser() *browser { return &browser{cookies: map[string]string{}} }

func (e *flowEnv) do(b *browser, method, target string) *httptest.ResponseRecorder {
	e.t.Helper()
	req := httptest.NewRequest(method, target, nil)
	for k, v := range b.cookies {
		req.AddCookie(&http.Cookie{Name: k, Value: v})
	}
	w := httptest.NewRecorder()
	e.router.ServeHTTP(w, req)
	for _, c := range w.Result().Cookies() {
		if c.MaxAge < 0 || c.Value == "" {
			delete(b.cookies, c.Name)
		} else {
			b.cookies[c.Name] = c.Value
		}
	}
	return w
}

// signIn runs a whole provider round trip and returns the final redirect.
func (e *flowEnv) signIn(b *browser, provider, code, query string) *url.URL {
	e.t.Helper()
	start := "/api/auth/" + provider + "/login"
	if query != "" {
		start += "?" + query
	}
	w := e.do(b, http.MethodGet, start)
	if w.Code != http.StatusTemporaryRedirect {
		e.t.Fatalf("start %s: status %d", start, w.Code)
	}
	loc, _ := url.Parse(w.Header().Get("Location"))
	state := loc.Query().Get("state")
	if state == "" {
		// Not sent to the provider (e.g. a link without a session).
		return loc
	}
	cb := fmt.Sprintf("/api/auth/%s/callback?state=%s&code=%s", provider, url.QueryEscape(state), url.QueryEscape(code))
	w = e.do(b, http.MethodGet, cb)
	if w.Code != http.StatusTemporaryRedirect {
		e.t.Fatalf("callback: status %d body %s", w.Code, w.Body.String())
	}
	dest, _ := url.Parse(w.Header().Get("Location"))
	return dest
}

func (e *flowEnv) me(b *browser) string {
	e.t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/auth/me", nil)
	for k, v := range b.cookies {
		req.AddCookie(&http.Cookie{Name: k, Value: v})
	}
	w := httptest.NewRecorder()
	e.router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		return ""
	}
	// Cheap extraction: the account key is the "user_id" field.
	body := w.Body.String()
	i := strings.Index(body, `"user_id":"`)
	if i < 0 {
		return ""
	}
	rest := body[i+len(`"user_id":"`):]
	return rest[:strings.Index(rest, `"`)]
}

func providersOf(t *testing.T, userID string) []string {
	t.Helper()
	ids, err := db.ListIdentities(userID)
	if err != nil {
		t.Fatal(err)
	}
	out := []string{}
	for _, i := range ids {
		out = append(out, i.Provider)
	}
	return out
}

func TestNewGoogleAccount(t *testing.T) {
	e := newFlowEnv(t)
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
	if !strings.HasPrefix(userID, "u_") {
		t.Errorf("Google account key = %q; want an opaque u_ key", userID)
	}
	if dest.Path != "/library" {
		t.Errorf("new account redirected to %s; want /library (open signups approve at once)", dest)
	}
	acct, err := db.GetAccountEmail(userID)
	if err != nil {
		t.Fatal(err)
	}
	if acct.Email != email || !acct.EmailVerified || acct.EmailSource != "google" || acct.NotifyOptIn {
		t.Errorf("account email = %+v; want the verified Google address, not opted in", acct)
	}
	u, _ := db.GetUserByID(userID)
	if u == nil || u.Username != "Jane Doe" || u.Status != db.UserStatusApproved {
		t.Errorf("user = %+v; want username Jane Doe, approved", u)
	}
	if u != nil && (u.SignupSource != "open" || u.DisplayName != "Jane Doe" || u.LastSeenAt == nil || len(u.Providers) != 1) {
		t.Errorf("signup bookkeeping = source %q, display %q, last seen %v, providers %v", u.SignupSource, u.DisplayName, u.LastSeenAt, u.Providers)
	}

	// Signing in again resolves the same account.
	b2 := newBrowser()
	e.signIn(b2, "google", "c1", "")
	if got := e.me(b2); got != userID {
		t.Errorf("second sign-in landed in %q; want %q", got, userID)
	}
}

func TestLegacyAccountIsClaimedOnceThenPinned(t *testing.T) {
	e := newFlowEnv(t)
	login := unique("octo")
	// An account from before identities: user_id is the login, no identity.
	if _, err := db.DB.Exec(`INSERT INTO users (user_id, username, status) VALUES ($1, $1, 'approved')`, login); err != nil {
		t.Fatal(err)
	}
	e.track(login)

	// Someone who registered the login (the owner renamed away) signs in
	// first: nothing ties the account to their id, so they are refused, and
	// no second account is made under the name.
	e.github.identities["early-squatter"] = &ProviderIdentity{Provider: "github", Subject: unique("0"), Login: login, Name: "Squatter"}
	b0 := newBrowser()
	dest := e.signIn(b0, "github", "early-squatter", "")
	if dest.Path != "/login" || dest.Query().Get("error") != "account_unverified" {
		t.Errorf("unverified claim redirected to %s; want /login?error=account_unverified", dest)
	}
	if got := e.me(b0); got != "" {
		e.track(got)
		t.Fatalf("unverified claim signed in as %q", got)
	}
	if ids, _ := db.ListIdentities(login); len(ids) != 0 {
		t.Fatalf("unverified claim linked %v", ids)
	}

	owner := unique("1")
	e.github.legacy[login] = owner
	e.github.identities["owner"] = &ProviderIdentity{Provider: "github", Subject: owner, Login: login, Name: "Octo", Email: login + "@example.com", EmailVerified: true}
	b := newBrowser()
	dest = e.signIn(b, "github", "owner", "redirect=/library")
	if got := e.me(b); got != login {
		t.Fatalf("legacy owner signed in to %q; want %q", got, login)
	}
	if dest.Path != "/library" {
		t.Errorf("approved user redirected to %s; want /library", dest)
	}
	if acct, _ := db.GetAccountEmail(login); acct.Email != login+"@example.com" {
		t.Errorf("legacy account email = %q; want it filled from the identity", acct.Email)
	}

	// Once pinned, someone else with the same login gets an account of
	// their own, never the owner's library.
	e.github.identities["squatter"] = &ProviderIdentity{Provider: "github", Subject: unique("2"), Login: login, Name: "Squatter"}
	b2 := newBrowser()
	e.signIn(b2, "github", "squatter", "")
	got := e.me(b2)
	if got == "" {
		t.Fatal("new user not signed in")
	}
	e.track(got)
	if got == login {
		t.Fatal("a different account with the same login signed in to the original owner's account")
	}
	if !strings.HasPrefix(got, "u_") {
		t.Errorf("new account with a taken login got key %q; want an opaque key", got)
	}
}

func TestNewAccountGetsTheProvidersKey(t *testing.T) {
	e := newFlowEnv(t)
	login := unique("newbie")
	e.github.identities["c"] = &ProviderIdentity{Provider: "github", Subject: unique("3"), Login: login, Name: "New Bie"}
	b := newBrowser()
	e.signIn(b, "github", "c", "")
	got := e.me(b)
	e.track(got)
	if got != login {
		t.Errorf("new account key = %q; want the login %q", got, login)
	}
	if got := e.username(got); got != login {
		t.Errorf("username = %q; want the login %q", got, login)
	}
	if acct, _ := db.GetAccountEmail(got); acct.Email != "" {
		t.Errorf("account email = %q; want none without a verified address", acct.Email)
	}
	// A provider without AccountKeys gets an opaque key.
	email := unique("plain") + "@example.com"
	e.google.identities["p"] = &ProviderIdentity{Provider: "google", Subject: unique("p"), Login: email, Name: "Plain Person"}
	b2 := newBrowser()
	e.signIn(b2, "google", "p", "")
	plain := e.me(b2)
	e.track(plain)
	if !strings.HasPrefix(plain, "u_") {
		t.Errorf("account key = %q; want an opaque key", plain)
	}
	if got := e.username(plain); got != "Plain Person" {
		t.Errorf("username = %q; want the display name", got)
	}
}

// A provider's callback alias completes the same sign-in.
func TestCallbackAlias(t *testing.T) {
	e := newFlowEnv(t)
	login := unique("alias")
	e.github.identities["a"] = &ProviderIdentity{Provider: "github", Subject: unique("a"), Login: login}
	b := newBrowser()
	w := e.do(b, http.MethodGet, "/api/auth/github/login")
	loc, _ := url.Parse(w.Header().Get("Location"))
	state := loc.Query().Get("state")
	w = e.do(b, http.MethodGet, "/api/auth/callback?state="+url.QueryEscape(state)+"&code=a")
	if w.Code != http.StatusTemporaryRedirect {
		t.Fatalf("alias callback: status %d body %s", w.Code, w.Body.String())
	}
	got := e.me(b)
	e.track(got)
	if got != login {
		t.Errorf("signed in as %q; want %q", got, login)
	}
}

func (e *flowEnv) username(userID string) string {
	e.t.Helper()
	var u string
	if err := db.DB.QueryRow(`SELECT username FROM users WHERE user_id = $1`, userID).Scan(&u); err != nil {
		e.t.Fatalf("username of %q: %v", userID, err)
	}
	return u
}

func TestMatchingEmailAsksToLinkInsteadOfCreating(t *testing.T) {
	e := newFlowEnv(t)
	login := unique("linker")
	email := login + "@example.com"
	ghSub := unique("4")
	e.github.identities["gh"] = &ProviderIdentity{Provider: "github", Subject: ghSub, Login: login, Email: email, EmailVerified: true}
	e.google.identities["g"] = &ProviderIdentity{Provider: "google", Subject: unique("g"), Login: email, Name: "Linker", Email: email, EmailVerified: true}

	// The account exists, via GitHub.
	b := newBrowser()
	e.signIn(b, "github", "gh", "")
	userID := e.me(b)
	e.track(userID)

	// A fresh browser signs in with Google using the same verified address.
	b2 := newBrowser()
	dest := e.signIn(b2, "google", "g", "")
	if dest.Path != "/login" || dest.Query().Get("account_exists") != "1" {
		t.Fatalf("redirected to %s; want /login?account_exists=1", dest)
	}
	if e.me(b2) != "" {
		t.Fatal("a session was issued before the identity was linked")
	}
	if b2.cookies[pendingLinkCookie] == "" {
		t.Fatal("no pending-link cookie set")
	}
	w := e.do(b2, http.MethodGet, "/api/auth/pending-link")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"existing_providers":["github"]`) {
		t.Errorf("pending-link = %d %s", w.Code, w.Body.String())
	}

	// Another browser holding only the URL cannot complete it.
	b3 := newBrowser()
	e.signIn(b3, "github", "gh", "pending=1")
	if got := providersOf(t, userID); len(got) != 1 {
		t.Fatalf("identity linked from a browser without the pending cookie: %v", got)
	}

	// The browser that started it signs in with GitHub and the link completes.
	dest = e.signIn(b2, "github", "gh", "pending=1")
	if dest.Path != "/settings/account" || dest.Query().Get("linked") != "google" {
		t.Errorf("redirected to %s; want /settings/account?linked=google", dest)
	}
	if got := providersOf(t, userID); strings.Join(got, ",") != "github,google" {
		t.Errorf("providers = %v; want github,google", got)
	}
	if b2.cookies[pendingLinkCookie] != "" {
		t.Error("pending-link cookie not cleared")
	}

	// Google now signs in to the same account.
	b4 := newBrowser()
	e.signIn(b4, "google", "g", "")
	if got := e.me(b4); got != userID {
		t.Errorf("Google sign-in after linking landed in %q; want %q", got, userID)
	}
}

func TestConnectAndDisconnectFromSettings(t *testing.T) {
	e := newFlowEnv(t)
	login := unique("settings")
	e.github.identities["gh"] = &ProviderIdentity{Provider: "github", Subject: unique("5"), Login: login, Email: login + "@example.com", EmailVerified: true}
	gEmail := unique("other") + "@gmail.com"
	e.google.identities["g"] = &ProviderIdentity{Provider: "google", Subject: unique("g"), Login: gEmail, Email: gEmail, EmailVerified: true}

	b := newBrowser()
	e.signIn(b, "github", "gh", "")
	userID := e.me(b)
	e.track(userID)

	// Disconnecting the only method is refused.
	if w := e.do(b, http.MethodDelete, "/api/auth/identities/github"); w.Code != http.StatusConflict {
		t.Errorf("unlinking the last method: status %d; want 409", w.Code)
	}

	// A link started without a session is sent to sign in instead.
	anon := newBrowser()
	if dest := e.signIn(anon, "google", "g", "link=1"); dest.Path != "/login" {
		t.Errorf("anonymous link redirected to %s; want /login", dest)
	}

	// A link callback arriving in a browser without the flow cookie fails.
	w := e.do(b, http.MethodGet, "/api/auth/google/login?link=1")
	state := mustState(t, w)
	delete(b.cookies, flowCookie)
	w = e.do(b, http.MethodGet, "/api/auth/google/callback?code=g&state="+url.QueryEscape(state))
	if loc := w.Header().Get("Location"); !strings.Contains(loc, "link_error=session") {
		t.Errorf("link without flow cookie redirected to %s; want link_error=session", loc)
	}

	dest := e.signIn(b, "google", "g", "link=1")
	if dest.Query().Get("linked") != "google" {
		t.Fatalf("link redirected to %s; want linked=google", dest)
	}
	if got := providersOf(t, userID); strings.Join(got, ",") != "github,google" {
		t.Fatalf("providers = %v", got)
	}

	// The notification address can be switched to the Google one...
	w = e.doJSON(b, http.MethodPut, "/api/auth/account-email", fmt.Sprintf(`{"email":%q,"notify_opt_in":true}`, gEmail))
	if w.Code != http.StatusOK {
		t.Fatalf("set account email: %d %s", w.Code, w.Body.String())
	}
	acct, _ := db.GetAccountEmail(userID)
	if acct.Email != gEmail || acct.EmailSource != "google" || !acct.NotifyOptIn {
		t.Errorf("account email = %+v", acct)
	}
	// ...but not to an address no identity verified.
	w = e.doJSON(b, http.MethodPut, "/api/auth/account-email", `{"email":"someone@else.com","notify_opt_in":true}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Errorf("unverified address: status %d; want 422", w.Code)
	}

	// The same Google identity cannot be linked to a second account.
	other := unique("second")
	e.github.identities["gh2"] = &ProviderIdentity{Provider: "github", Subject: unique("6"), Login: other}
	b2 := newBrowser()
	e.signIn(b2, "github", "gh2", "")
	e.track(e.me(b2))
	if dest := e.signIn(b2, "google", "g", "link=1"); dest.Query().Get("link_error") != "identity_in_use" {
		t.Errorf("linking a used identity redirected to %s; want link_error=identity_in_use", dest)
	}

	if w := e.do(b, http.MethodDelete, "/api/auth/identities/github"); w.Code != http.StatusNoContent {
		t.Errorf("unlinking github with google left: status %d", w.Code)
	}
	if got := providersOf(t, userID); strings.Join(got, ",") != "google" {
		t.Errorf("providers after unlink = %v", got)
	}
}

func TestLoginEntryForwardsToChooser(t *testing.T) {
	e := newFlowEnv(t)
	w := e.do(newBrowser(), http.MethodGet, "/api/auth/login?invite=abc&redirect=/share/x")
	loc, _ := url.Parse(w.Header().Get("Location"))
	if loc.Path != "/login" || loc.Query().Get("invite") != "abc" || loc.Query().Get("redirect") != "/share/x" {
		t.Errorf("entry redirected to %s; want /login with invite and redirect kept", loc)
	}

	// A sign-up button's intent reaches the page; an unknown one does not.
	w = e.do(newBrowser(), http.MethodGet, "/api/auth/login?intent=signup")
	loc, _ = url.Parse(w.Header().Get("Location"))
	if loc.Path != "/login" || loc.Query().Get("intent") != "signup" {
		t.Errorf("sign-up entry redirected to %s; want /login with intent=signup", loc)
	}
	w = e.do(newBrowser(), http.MethodGet, "/api/auth/login?intent=other")
	loc, _ = url.Parse(w.Header().Get("Location"))
	if loc.Query().Has("intent") {
		t.Errorf("unknown intent redirected to %s; want it dropped", loc)
	}

	// A bare invite link lands on the home page, keeping the invite.
	w = e.do(newBrowser(), http.MethodGet, "/api/auth/login?invite=abc")
	loc, _ = url.Parse(w.Header().Get("Location"))
	if loc.Path != "/" || loc.Query().Get("invite") != "abc" {
		t.Errorf("bare invite redirected to %s; want / with invite kept", loc)
	}

	// With a single provider the sign-in page is still shown.
	providers = []Provider{e.github}
	w = e.do(newBrowser(), http.MethodGet, "/api/auth/login")
	if loc, _ := url.Parse(w.Header().Get("Location")); loc.Path != "/login" {
		t.Errorf("single provider entry redirected to %s; want /login", loc)
	}
}

func mustState(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	loc, err := url.Parse(w.Header().Get("Location"))
	if err != nil || loc.Query().Get("state") == "" {
		t.Fatalf("no state in %q", w.Header().Get("Location"))
	}
	return loc.Query().Get("state")
}

func (e *flowEnv) doJSON(b *browser, method, target, body string) *httptest.ResponseRecorder {
	e.t.Helper()
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	for k, v := range b.cookies {
		req.AddCookie(&http.Cookie{Name: k, Value: v})
	}
	w := httptest.NewRecorder()
	e.router.ServeHTTP(w, req)
	return w
}

func TestInviteStatusWithOpenSignups(t *testing.T) {
	e := newFlowEnv(t)
	live, err := db.CreateInviteLink(db.NewInviteLink{Label: unique("live")})
	if err != nil {
		t.Fatal(err)
	}
	w := e.do(newBrowser(), http.MethodGet, "/api/auth/invite-status?invite="+url.QueryEscape(live.Token))
	var body struct{ Status string }
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if w.Code != http.StatusOK || body.Status != "none" {
		t.Errorf("invite-status = %d %q; want 200 none (nothing to unlock)", w.Code, body.Status)
	}
}

// A callback URL started in one browser must not sign in another.
func TestSignInCallbackIsBoundToStartingBrowser(t *testing.T) {
	e := newFlowEnv(t)
	login := unique("attacker")
	e.github.identities["atk"] = &ProviderIdentity{Provider: "github", Subject: unique("7"), Login: login, Email: login + "@example.com", EmailVerified: true}

	attacker := newBrowser()
	state := mustState(t, e.do(attacker, http.MethodGet, "/api/auth/github/login"))

	victim := newBrowser()
	w := e.do(victim, http.MethodGet, "/api/auth/github/callback?code=atk&state="+url.QueryEscape(state))
	if loc := w.Header().Get("Location"); !strings.Contains(loc, "error=auth_failed") {
		t.Errorf("foreign callback redirected to %s; want error=auth_failed", loc)
	}
	if got := e.me(victim); got != "" {
		e.track(got)
		t.Fatalf("victim browser signed in as %q through the attacker's callback", got)
	}

	// The state was consumed by the refused attempt: the attacker cannot
	// reuse it either.
	e.do(attacker, http.MethodGet, "/api/auth/github/callback?code=atk&state="+url.QueryEscape(state))
	if got := e.me(attacker); got != "" {
		e.track(got)
		t.Errorf("state replayed after a refused callback signed in %q", got)
	}

	// A victim who has a flow cookie of their own is refused too.
	mustState(t, e.do(victim, http.MethodGet, "/api/auth/github/login"))
	state = mustState(t, e.do(attacker, http.MethodGet, "/api/auth/github/login"))
	e.do(victim, http.MethodGet, "/api/auth/github/callback?code=atk&state="+url.QueryEscape(state))
	if got := e.me(victim); got != "" {
		e.track(got)
		t.Fatalf("victim with own flow cookie signed in as %q", got)
	}
}

// Two sign-ins started in one browser (two tabs) both complete.
func TestSignInFlowsInTwoTabs(t *testing.T) {
	e := newFlowEnv(t)
	login := unique("tabs")
	e.github.identities["gh"] = &ProviderIdentity{Provider: "github", Subject: unique("8"), Login: login, Email: login + "@example.com", EmailVerified: true}

	b := newBrowser()
	first := mustState(t, e.do(b, http.MethodGet, "/api/auth/github/login"))
	second := mustState(t, e.do(b, http.MethodGet, "/api/auth/github/login"))
	if first == second {
		t.Fatal("two flows got the same state")
	}
	e.do(b, http.MethodGet, "/api/auth/github/callback?code=gh&state="+url.QueryEscape(first))
	userID := e.me(b)
	if userID == "" {
		t.Fatal("first tab's sign-in did not complete after a second was started")
	}
	e.track(userID)
	e.do(b, http.MethodGet, "/api/auth/github/callback?code=gh&state="+url.QueryEscape(second))
	if got := e.me(b); got != userID {
		t.Errorf("second tab signed in as %q; want %q", got, userID)
	}
}
