package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/oauth2"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/ext"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/logsafe"
	"github.com/Jumpst3r/amberglow/backend/middleware"
	"github.com/Jumpst3r/amberglow/backend/secevent"
)

const (
	// flowCookie binds every sign-in flow to the browser that started it
	// (see flowBinding). Lax, because it has to survive the redirect back
	// from the provider.
	flowCookie = "oauth_flow"
	// pendingLinkCookie holds the token of an identity waiting to be linked
	// to the existing account that owns its address. Never put in a URL.
	pendingLinkCookie = "pending_link"
	stateTTL          = 10 * time.Minute
	pendingLinkTTL    = 15 * time.Minute
)

// safeRedirectPath validates that path is a relative URL (starts with /, no
// protocol) to prevent open-redirect attacks.
func safeRedirectPath(path string) string {
	if path == "" {
		return ""
	}
	isRelative := strings.HasPrefix(path, "/")
	hasProtocol := strings.Contains(path, "://")
	isProtocolRelative := strings.HasPrefix(path, "//")
	if !isRelative || hasProtocol || isProtocolRelative || strings.Contains(path, "\\") {
		return ""
	}
	if len(path) > 512 {
		return ""
	}
	// Browsers drop tabs and newlines from a URL before reading it, so
	// "/\t/evil.example" arrives as "//evil.example", another site.
	for i := 0; i < len(path); i++ {
		if path[i] < 0x20 || path[i] == 0x7f {
			return ""
		}
	}
	if u, err := url.Parse(path); err != nil || u.Scheme != "" || u.Host != "" {
		return ""
	}
	return path
}

func isSecureCookie() bool {
	return os.Getenv("COOKIE_SECURE") != "false"
}

// setStrictCookie sets an HttpOnly cookie with the given SameSite mode (Lax
// for the cookies that must survive the redirect back from a provider).
func setStrictCookie(c *gin.Context, name, value string, maxAge int, sameSite http.SameSite) {
	c.SetSameSite(sameSite)
	c.SetCookie(name, value, maxAge, "/", "", isSecureCookie(), true)
}

// sessionHintCookie is a readable companion to auth_token: same lifetime, no
// secret in it. The page's boot script (frontend/public/theme-init.js) reads
// it to decide, before the bundle runs, whether to paint the signed-in app's
// outline or leave the canvas for the landing page. A localStorage flag could
// not tell that the HttpOnly session had expired.
const sessionHintCookie = "signed_in"

// setSessionCookie sets (or, with an empty token, clears) the session cookie
// and its readable hint together.
func setSessionCookie(c *gin.Context, token string) {
	setSessionCookieFor(c, token, middleware.SessionTTL)
}

// setSessionCookieFor is setSessionCookie for a token valid for ttl.
func setSessionCookieFor(c *gin.Context, token string, ttl time.Duration) {
	maxAge, hint := int(ttl/time.Second), "1"
	if maxAge < 1 {
		maxAge = 1
	}
	if token == "" {
		maxAge, hint = -1, ""
	}
	setStrictCookie(c, "auth_token", token, maxAge, http.SameSiteStrictMode)
	c.SetSameSite(http.SameSiteLaxMode)
	c.SetCookie(sessionHintCookie, hint, maxAge, "/", "", isSecureCookie(), false)
}

// frontendURL returns the base frontend URL without a trailing slash.
func frontendURL() string {
	return strings.TrimRight(validFrontendURL(), "/")
}

// FrontendURL is the app's base URL without a trailing slash ("" when the
// app is served from the API's own origin), where the browser is sent after
// a flow that ends in the app.
func FrontendURL() string { return frontendURL() }

// validFrontendURL returns the configured FRONTEND_URL after validating it is
// a same-origin or relative path. Falls back to "/" if the value looks unsafe.
func validFrontendURL() string {
	raw := os.Getenv("FRONTEND_URL")
	if raw == "" {
		return "http://localhost:5173"
	}
	// Block javascript:, data:, and protocol-relative URLs.
	lower := strings.ToLower(strings.TrimSpace(raw))
	if strings.HasPrefix(lower, "javascript:") || strings.HasPrefix(lower, "data:") || strings.HasPrefix(raw, "//") {
		return "/"
	}
	return raw
}

func RegisterRoutes(r *gin.RouterGroup) {
	signInLimiter := middleware.RateLimiter(middleware.SignInLimit())
	r.GET("/auth/providers", providersHandler)
	// The provider-neutral entry point every "Log in" link, invite QR code
	// and share link uses. It always forwards to the sign-in page, even with
	// a single provider, so people see what they are signing in with first.
	r.GET("/auth/login", loginEntryHandler)
	for _, p := range providers {
		name := p.Name()
		// Each start writes a state row and each callback costs a token
		// exchange with the provider, for anyone: bounded per client.
		r.GET("/auth/"+name+"/login", signInLimiter, providerLoginHandler(name))
		r.GET("/auth/"+name+"/callback", signInLimiter, providerCallbackHandler(name))
		if a, ok := p.(CallbackAliases); ok {
			for _, path := range a.CallbackAliases() {
				r.GET(path, signInLimiter, providerCallbackHandler(name))
			}
		}
	}
	passwordRoutes(r)

	r.GET("/auth/invite-status", inviteStatusHandler)
	r.GET("/auth/pending-link", pendingLinkHandler)
	r.DELETE("/auth/pending-link", cancelPendingLinkHandler)
	r.GET("/auth/identities", listIdentitiesHandler)
	r.DELETE("/auth/identities/:provider", unlinkIdentityHandler)
	r.PUT("/auth/account-email", setAccountEmailHandler)

	// Signing out changes state, so it is a POST: a GET (an <img> in a
	// shared answer, a link on another site) must not sign anyone out. The
	// GET only shows a page with a sign-out button, for links still pointing
	// here (an app tab opened before this changed, a bookmark).
	r.POST("/auth/logout", logoutHandler)
	r.GET("/auth/logout", logoutPageHandler)
	r.GET("/auth/me", meHandler)
	r.GET("/auth/token", tokenHandler)
	r.GET("/auth/refresh-status", refreshStatusHandler)
	r.POST("/auth/revoke-tokens", revokeTokensHandler)
}

// providersHandler lists the configured sign-in providers for the sign-in page.
func providersHandler(c *gin.Context) {
	if !HasProviders() {
		// Single-user: the sign-in page asks for the password.
		c.JSON(http.StatusOK, gin.H{"providers": []string{"password"}})
		return
	}
	// "approval", "invite" or "open" (see package signup): what the sign-in
	// page tells someone new.
	mode := "open"
	if m, ok := ext.Signup.(interface{ SignupMode() string }); ok {
		mode = m.SignupMode()
	}
	c.JSON(http.StatusOK, gin.H{"providers": providerNames(), "labels": providerLabels(), "signup": mode})
}

// inviteStatusHandler tells the sign-in page what the invite it carries will
// do, before the person signs in (see ext.SignupPolicy.InviteStatus). With
// open signups there is nothing to unlock, so it is always "none". The tokens
// are long random strings, so answering reveals nothing that guessing could
// find.
func inviteStatusHandler(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	status := "none"
	if ext.Signup != nil {
		status = ext.Signup.InviteStatus(c.Query("invite"))
	}
	c.JSON(http.StatusOK, gin.H{"status": status})
}

// loginQuery carries the flow parameters a sign-in link may hold.
func loginQuery(c *gin.Context) url.Values {
	q := url.Values{}
	if p := safeRedirectPath(c.Query("redirect")); p != "" {
		q.Set("redirect", p)
	}
	if inv := c.Query("invite"); inv != "" {
		q.Set("invite", inv)
	}
	// A sign-up button's link: the page words itself for a new account. Any
	// other value is dropped, so the page only ever sees the one it knows.
	if c.Query("intent") == "signup" {
		q.Set("intent", "signup")
	}
	return q
}

func withQuery(path string, q url.Values) string {
	if len(q) == 0 {
		return path
	}
	return path + "?" + q.Encode()
}

func loginEntryHandler(c *gin.Context) {
	if len(providers) == 0 {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "no sign-in provider is configured"})
		return
	}
	q := loginQuery(c)
	// A bare invite link (the kind an admin copies) is a first visit: show the
	// home page so the person sees what this is before being asked to sign
	// in; its sign-in buttons carry the invite on to /login. Links that also
	// name a redirect (a share page's own sign-in) go straight to the chooser.
	if q.Get("invite") != "" && q.Get("redirect") == "" {
		c.Redirect(http.StatusTemporaryRedirect, withQuery(frontendURL()+"/", url.Values{"invite": q["invite"]}))
		return
	}
	c.Redirect(http.StatusTemporaryRedirect, withQuery(frontendURL()+"/login", q))
}

func providerLoginHandler(name string) gin.HandlerFunc {
	return func(c *gin.Context) {
		p := lookupProvider(name)
		if p == nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "sign-in provider not configured"})
			return
		}
		startLogin(c, p)
	}
}

func startLogin(c *gin.Context, p Provider) {
	binding, err0 := browserBinding(c)
	random, err1 := generateState()
	nonce, err2 := generateState()
	if err := errors.Join(err0, err1, err2); err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to generate state"})
		return
	}
	state := random + "." + bindingTag(binding)
	st := db.OAuthState{
		Provider:     p.Name(),
		RedirectPath: safeRedirectPath(c.Query("redirect")),
		InviteToken:  c.Query("invite"),
		OIDCNonce:    nonce,
		PKCEVerifier: oauth2.GenerateVerifier(),
	}

	// Connecting another sign-in method to the account signed in here. The
	// session cookie is SameSite=Strict, so a link started from another site
	// arrives without it and is refused below.
	if c.Query("link") == "1" {
		user := sessionUser(c)
		if user == nil {
			c.Redirect(http.StatusTemporaryRedirect, withQuery(frontendURL()+"/login", url.Values{"redirect": {"/settings/account"}}))
			return
		}
		st.LinkUserID = user.Email
		st.RedirectPath = "/settings/account"
	}

	// Signing in to an existing account to finish linking a pending identity.
	if c.Query("pending") == "1" {
		if token, err := c.Cookie(pendingLinkCookie); err == nil && token != "" {
			st.PendingLink = token
		}
	}

	if err := db.SaveOAuthState(state, st, time.Now().Add(stateTTL)); err != nil {
		logging.Ctx(c.Request.Context()).Errorf("auth: failed to save OAuth state: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to start sign-in"})
		return
	}
	db.CleanupExpiredOAuthStates()
	c.Redirect(http.StatusTemporaryRedirect, p.AuthCodeURL(state, nonce, st.PKCEVerifier))
}

// SessionUser is the account signed in with a browser session, or nil (an
// extension token or no session at all).
func SessionUser(c *gin.Context) *middleware.UserClaims { return sessionUser(c) }

// ClearSession signs the browser out.
func ClearSession(c *gin.Context) { setSessionCookie(c, "") }

// sessionUser returns the cookie-authenticated user, or nil. Browser-extension
// keys never count: they must not be able to change how the account signs in.
func sessionUser(c *gin.Context) *middleware.UserClaims {
	if middleware.GetExtensionAuth(c) != nil {
		return nil
	}
	return middleware.GetUser(c)
}

func authFailed(c *gin.Context, reason string) {
	q := url.Values{"error": {reason}}
	c.Redirect(http.StatusTemporaryRedirect, withQuery(frontendURL()+"/login", q))
}

func linkResult(c *gin.Context, key, value string) {
	c.Redirect(http.StatusTemporaryRedirect, withQuery(frontendURL()+"/settings/account", url.Values{key: {value}}))
}

// flowFailed records a callback that failed before the account was known: a
// failed sign-in, or a failed attempt to link a sign-in method to the account
// that started the flow.
func flowFailed(c *gin.Context, st db.OAuthState, provider, reason string) {
	if st.LinkUserID != "" {
		secevent.Record(c, secevent.Event{Type: secevent.IdentityLinked, Outcome: secevent.Failure, Subject: st.LinkUserID, Provider: provider, Reason: reason})
		return
	}
	secevent.Record(c, secevent.Event{Type: secevent.SignIn, Outcome: secevent.Failure, Provider: provider, Reason: reason})
}

func providerCallbackHandler(name string) gin.HandlerFunc {
	return func(c *gin.Context) {
		p := lookupProvider(name)
		if p == nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "sign-in provider not configured"})
			return
		}
		callback(c, p)
	}
}

// CallbackHostsEnv lists the hosts, comma-separated, an OAuth callback may
// complete on, as middleware.PublicHost reports them: the host of the app's
// registered redirect URLs, typically. A callback that arrives on any other
// host (an API hostname reached directly, bypassing the front end and any
// access control in front of it) is refused. Unset, any host is accepted.
const CallbackHostsEnv = "OAUTH_CALLBACK_HOSTS"

// callbackHosts reads CallbackHostsEnv, normalised (see normalizeHost).
func callbackHosts() []string {
	var out []string
	for _, h := range strings.Split(os.Getenv(CallbackHostsEnv), ",") {
		if h = normalizeHost(h); h != "" {
			out = append(out, h)
		}
	}
	return out
}

// normalizeHost lower-cases a host[:port] and drops a trailing dot and the
// https port.
func normalizeHost(h string) string {
	h = strings.ToLower(strings.TrimSpace(h))
	h = strings.TrimSuffix(h, ":443")
	return strings.TrimSuffix(h, ".")
}

// callbackHostAllowed reports whether this callback arrived on a host
// CallbackHostsEnv allows.
func callbackHostAllowed(c *gin.Context) bool {
	allowed := callbackHosts()
	if len(allowed) == 0 {
		return true
	}
	host := normalizeHost(middleware.PublicHost(c))
	for _, h := range allowed {
		if h == host {
			return true
		}
	}
	return false
}

func callback(c *gin.Context, p Provider) {
	// Before the state is used up: a callback replayed on a host it was not
	// meant for (say, an API hostname outside the front end's access
	// control) must not complete the sign-in.
	if !callbackHostAllowed(c) {
		logging.Ctx(c.Request.Context()).Warnf("auth: %s callback on a host %s does not list (denying login)", p.Name(), CallbackHostsEnv)
		secevent.Record(c, secevent.Event{Type: secevent.SignIn, Outcome: secevent.Failure, Provider: p.Name(), Reason: "callback_host"})
		authFailed(c, "auth_failed")
		return
	}
	stateParam := c.Query("state")
	st, ok := db.ConsumeOAuthState(stateParam)
	if !ok || st.Provider != p.Name() {
		logging.Ctx(c.Request.Context()).Errorf("auth: OAuth state verification failed (provider=%s, state_present=%v)", p.Name(), stateParam != "")
		secevent.Record(c, secevent.Event{Type: secevent.SignIn, Outcome: secevent.Failure, Provider: p.Name(), Reason: "state_invalid"})
		authFailed(c, "auth_failed")
		return
	}

	// The callback must arrive in the browser that started the flow.
	// Otherwise someone could start a sign-in, keep the callback URL and get
	// a victim to open it, signing the victim in to the attacker's account
	// (login CSRF), or linking the attacker's identity to the victim's.
	if !stateBoundToBrowser(c, stateParam) {
		logging.Ctx(c.Request.Context()).Warnf("auth: OAuth callback from a browser that did not start the flow (provider=%s)", p.Name())
		flowFailed(c, st, p.Name(), "browser_mismatch")
		if st.LinkUserID != "" {
			linkResult(c, "link_error", "session")
			return
		}
		authFailed(c, "auth_failed")
		return
	}

	// The person declined at the provider's consent screen.
	if c.Query("error") != "" {
		if st.LinkUserID != "" {
			linkResult(c, "link_error", "cancelled")
			return
		}
		authFailed(c, "cancelled")
		return
	}

	ident, err := p.Exchange(c.Request.Context(), c.Query("code"), st.OIDCNonce, st.PKCEVerifier)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("auth: %s sign-in failed: %v", p.Name(), err)
		flowFailed(c, st, p.Name(), "provider_exchange")
		if st.LinkUserID != "" {
			linkResult(c, "link_error", "provider")
			return
		}
		authFailed(c, "auth_failed")
		return
	}

	if st.LinkUserID != "" {
		finishLink(c, st.LinkUserID, ident)
		return
	}

	userID, created, err := resolveAccount(c, ident, st)
	if errors.Is(err, ErrLegacyAccountUnverified) {
		logging.Ctx(c.Request.Context()).Warnf("auth: %s sign-in matches an older account it cannot be verified to own (denying login)", p.Name())
		secevent.Record(c, secevent.Event{Type: secevent.SignIn, Outcome: secevent.Failure, Provider: p.Name(), Reason: "legacy_unverified"})
		authFailed(c, "account_unverified")
		return
	}
	if errors.Is(err, db.ErrSignupAddressLimit) {
		logging.Ctx(c.Request.Context()).Warnf("auth: new %s account refused: its address created %s accounts today", p.Name(), os.Getenv(SignupPerIPEnv))
		secevent.Record(c, secevent.Event{Type: secevent.SignIn, Outcome: secevent.Failure, Provider: p.Name(), Reason: "signup_address_limit"})
		authFailed(c, "signup_limited")
		return
	}
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("auth: resolving %s identity failed: %v (denying login)", p.Name(), err)
		secevent.Record(c, secevent.Event{Type: secevent.SignIn, Outcome: secevent.Failure, Provider: p.Name(), Reason: "account_resolution"})
		authFailed(c, "auth_failed")
		return
	}
	if userID == "" {
		// resolveAccount sent the person to the "you already have an
		// account" page.
		return
	}

	grantIfAdmin(userID, ident)
	if err := db.RecordIdentitySignIn(userID, toDBIdentity(ident), accountUsername(ident)); err != nil {
		logging.Ctx(c.Request.Context()).Errorf("auth: recording identity sign-in for %q: %v", logsafe.User(userID), err)
	}

	status, err := afterSignIn(userID, st.InviteToken, created)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("auth: approval check for %q failed: %v (denying login)", logsafe.User(userID), err)
		secevent.Record(c, secevent.Event{Type: secevent.SignIn, Outcome: secevent.Failure, Subject: userID, Provider: p.Name(), Reason: "approval_check"})
		authFailed(c, "auth_failed")
		return
	}
	if err := db.RecordSignIn(userID, db.SignInProfile{
		DisplayName:       displayName(ident),
		AvatarURL:         ident.AvatarURL,
		ProviderCreatedAt: ident.ProviderCreatedAt,
	}, status == db.UserStatusApproved); err != nil {
		// Activity tracking is informational; never deny a login over it.
		logging.Ctx(c.Request.Context()).Errorf("auth: failed to record sign-in for %q: %v", logsafe.User(userID), err)
	}

	linked := completePendingLink(c, userID, st.PendingLink)

	if !issueSession(c, userID, displayName(ident), ident.AvatarURL, status) {
		secevent.Record(c, secevent.Event{Type: secevent.SignIn, Outcome: secevent.Failure, Subject: userID, Provider: p.Name(), Reason: "session_issue"})
		return
	}
	secevent.Record(c, secevent.Event{
		Type:     secevent.SignIn,
		Subject:  userID,
		Provider: p.Name(),
		Detail:   map[string]any{"new_account": created, "status": status, "via_invite": st.InviteToken != ""},
	})

	// Redirect to the intended post-login destination, but only for approved
	// users. Pending users are sent to the root where the pending screen is shown.
	destination := frontendURL() + "/"
	switch {
	case linked != "":
		destination = withQuery(frontendURL()+"/settings/account", url.Values{"linked": {linked}})
	case status == db.UserStatusApproved && st.RedirectPath != "":
		destination = frontendURL() + st.RedirectPath
	}
	c.Redirect(http.StatusTemporaryRedirect, destination)
}

func toDBIdentity(p *ProviderIdentity) db.Identity {
	return db.Identity{
		Provider:      p.Provider,
		Subject:       p.Subject,
		Login:         p.Login,
		Email:         p.Email,
		EmailVerified: p.EmailVerified,
	}
}

// displayName is the name other people see for the account (collection
// owners, team lists). It must never be an email address.
func displayName(p *ProviderIdentity) string {
	name := strings.TrimSpace(p.Name)
	if name == "" || strings.Contains(name, "@") {
		local, _, _ := strings.Cut(p.Login, "@")
		return local
	}
	return name
}

// accountUsername is what users.username holds: what the provider chooses
// (see AccountKeys), else the display name.
func accountUsername(p *ProviderIdentity) string {
	if k := accountKeys(p); k != nil {
		if u := k.Username(p); u != "" {
			return u
		}
	}
	return displayName(p)
}

// resolveAccount finds or creates the account the identity signs in to.
// created reports a new account. An empty userID with a nil error means the
// response has already been written (a pending link was started).
func resolveAccount(c *gin.Context, ident *ProviderIdentity, st db.OAuthState) (userID string, created bool, err error) {
	userID, err = db.FindUserByIdentity(ident.Provider, ident.Subject)
	if err != nil || userID != "" {
		return userID, false, err
	}

	// An account from before identities existed, which the provider ties to
	// this identity by its immutable id. Linking it pins the subject from
	// then on.
	if k := accountKeys(ident); k != nil {
		legacy, err := k.LegacyAccount(ident)
		if err != nil {
			return "", false, err
		}
		if legacy != "" {
			err := db.LinkIdentity(legacy, toDBIdentity(ident))
			if err != nil && !errors.Is(err, db.ErrProviderAlreadyLinked) {
				return "", false, err
			}
			if errors.Is(err, db.ErrProviderAlreadyLinked) {
				// A concurrent sign-in claimed it first; resolve again.
				userID, err = db.FindUserByIdentity(ident.Provider, ident.Subject)
				if err != nil || userID == "" {
					return "", false, errors.Join(err, errors.New("legacy account claimed by another identity"))
				}
				return userID, false, nil
			}
			return legacy, false, nil
		}
	}

	// A verified address that already belongs to an account: do not create a
	// second, silently separate account. Ask the person to sign in to the
	// existing one, and link this identity then.
	if ident.EmailVerified && ident.Email != "" {
		existing, err := db.FindUserByVerifiedEmail(ident.Email)
		if err != nil {
			return "", false, err
		}
		if existing != "" {
			token, err := generateState()
			if err != nil {
				return "", false, err
			}
			if err := db.SavePendingLink(token, toDBIdentity(ident), displayName(ident), ident.AvatarURL, existing, pendingLinkTTL); err != nil {
				return "", false, err
			}
			setStrictCookie(c, pendingLinkCookie, token, int(pendingLinkTTL/time.Second), http.SameSiteLaxMode)
			q := loginQueryFromState(st)
			q.Set("account_exists", "1")
			c.Redirect(http.StatusTemporaryRedirect, withQuery(frontendURL()+"/login", q))
			return "", false, nil
		}
	}

	userID, err = createAccount(ident, st.InviteToken, signupAddress(c, ident))
	return userID, err == nil, err
}

// SignupPerIPEnv caps the new accounts one client address may create in a
// day (db.SignupAddressWindow); unset or 0 is no cap. Signing in to an
// existing account is never limited by it.
const SignupPerIPEnv = "SIGNUP_DAILY_LIMIT_PER_IP"

// signupPerIP reads SignupPerIPEnv.
func signupPerIP() int {
	raw := strings.TrimSpace(os.Getenv(SignupPerIPEnv))
	if raw == "" {
		return 0
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 {
		logging.Warnf("auth: %s=%q is not a whole number of accounts; no cap", SignupPerIPEnv, raw)
		return 0
	}
	return n
}

// signupAddress is the per-address cap a new account for ident counts
// against: none for an admin's own sign-in.
func signupAddress(c *gin.Context, ident *ProviderIdentity) db.SignupAddress {
	if isAdminEmail(ident) || middleware.IsAdminIdentity(ident.Provider, ident.Subject) {
		return db.SignupAddress{}
	}
	return db.SignupAddress{Key: middleware.ClientIP(c), Max: signupPerIP()}
}

func loginQueryFromState(st db.OAuthState) url.Values {
	q := url.Values{}
	if st.RedirectPath != "" {
		q.Set("redirect", st.RedirectPath)
	}
	if st.InviteToken != "" {
		q.Set("invite", st.InviteToken)
	}
	return q
}

// createAccount registers a new account for the identity. It gets the key
// its provider asks for (see AccountKeys) unless that key is already taken,
// e.g. by a renamed account, or must never be handed out (newKeyAllowed),
// and an opaque key otherwise.
func createAccount(ident *ProviderIdentity, inviteToken string, addr db.SignupAddress) (string, error) {
	var wanted string
	if k := accountKeys(ident); k != nil {
		wanted = k.NewAccountID(ident)
	}
	if !newKeyAllowed(wanted) {
		wanted = ""
	}
	for attempt := 0; attempt < 4; attempt++ {
		var userID string
		if attempt == 0 && wanted != "" {
			taken, err := db.UserIDTaken(wanted)
			if err != nil {
				return "", err
			}
			if !taken {
				userID = wanted
			}
		}
		if userID == "" {
			id, err := db.NewOpaqueUserID()
			if err != nil {
				return "", err
			}
			userID = id
		}
		// Before the approval decision: an ADMIN_EMAILS or ADMIN_USERS
		// identity skips the queue like any admin.
		grantIfAdmin(userID, ident)
		ok, err := db.CreateUserWithIdentityFrom(userID, accountUsername(ident), ident.AvatarURL,
			autoApprove(userID, inviteToken), toDBIdentity(ident), addr)
		if err != nil {
			if errors.Is(err, db.ErrIdentityInUse) {
				// The same identity signed in twice at once and the other
				// request created the account.
				if existing, ferr := db.FindUserByIdentity(ident.Provider, ident.Subject); ferr == nil && existing != "" {
					return existing, nil
				}
			}
			return "", err
		}
		if ok {
			return userID, nil
		}
	}
	return "", errors.New("could not allocate a user id")
}

// newKeyAllowed reports whether a new account may take key as its user_id. A
// reserved key (db.IsReservedUserID: "owner" is exempt from the storage
// limit, "system" is the usage ledger's own row) never, and neither may a key
// ADMIN_USERS lists: that entry names the account that holds the key, and a
// login registered later must not become an admin by matching it. Opaque
// keys (u_…) are minted by NewOpaqueUserID only.
func newKeyAllowed(key string) bool {
	return key != "" && !db.IsReservedUserID(key) && !middleware.NamedInAdminUsers(key) &&
		!strings.HasPrefix(strings.ToLower(key), "u_")
}

// autoApprove reports whether an account this sign-in creates starts out
// approved: always with open signups, otherwise as the policy decides.
func autoApprove(userID, inviteToken string) bool {
	if ext.Signup == nil {
		return true
	}
	return ext.Signup.AutoApprove(userID, inviteToken)
}

// afterSignIn returns the account's status after this sign-in, letting the
// signup policy promote it and do its bookkeeping. With open signups it only
// records, once, that the account arrived through an open signup.
func afterSignIn(userID, inviteToken string, created bool) (string, error) {
	if ext.Signup != nil {
		return ext.Signup.AfterSignIn(userID, inviteToken, created)
	}
	if created {
		if err := db.SetSignupSource(userID, "open", ""); err != nil {
			logging.Errorf("auth: recording signup source for %q: %v", logsafe.User(userID), err)
		}
	}
	return db.GetUserStatus(userID)
}

// completePendingLink links the pending identity named by the flow to userID,
// when the flow and this browser's cookie agree on it and userID is the
// account it was waiting for. Returns the linked provider, or "".
func completePendingLink(c *gin.Context, userID, flowToken string) string {
	cookieToken, _ := c.Cookie(pendingLinkCookie)
	if flowToken == "" && cookieToken == "" {
		return ""
	}
	// Whatever happens next, the pending link is used up.
	setStrictCookie(c, pendingLinkCookie, "", -1, http.SameSiteLaxMode)
	defer func() {
		if cookieToken != "" {
			db.DeletePendingLink(cookieToken)
		}
	}()
	if flowToken == "" || subtle.ConstantTimeCompare([]byte(flowToken), []byte(cookieToken)) != 1 {
		return ""
	}
	pl, err := db.GetPendingLink(flowToken)
	if err != nil || pl == nil || pl.TargetUserID != userID {
		return ""
	}
	if err := db.LinkIdentity(userID, pl.Identity); err != nil {
		logging.Ctx(c.Request.Context()).Errorf("auth: completing pending %s link for %q: %v", pl.Identity.Provider, logsafe.User(userID), err)
		secevent.Record(c, secevent.Event{Type: secevent.IdentityLinked, Outcome: secevent.Failure, Subject: userID, Provider: pl.Identity.Provider, Reason: "link_error"})
		return ""
	}
	secevent.Record(c, secevent.Event{Type: secevent.IdentityLinked, Subject: userID, Provider: pl.Identity.Provider, Detail: map[string]any{"via": "pending_link"}})
	return pl.Identity.Provider
}

// finishLink attaches the identity to the account that started a "connect
// another sign-in method" flow.
func finishLink(c *gin.Context, userID string, ident *ProviderIdentity) {
	err := db.LinkIdentity(userID, toDBIdentity(ident))
	failed := func(reason string) {
		secevent.Record(c, secevent.Event{Type: secevent.IdentityLinked, Outcome: secevent.Failure, Subject: userID, Provider: ident.Provider, Reason: reason})
	}
	switch {
	case errors.Is(err, db.ErrIdentityInUse):
		failed("identity_in_use")
		linkResult(c, "link_error", "identity_in_use")
		return
	case errors.Is(err, db.ErrProviderAlreadyLinked):
		failed("provider_already_linked")
		linkResult(c, "link_error", "provider_already_linked")
		return
	case err != nil:
		logging.Ctx(c.Request.Context()).Errorf("auth: linking %s for %q: %v", ident.Provider, logsafe.User(userID), err)
		failed("link_error")
		linkResult(c, "link_error", "provider")
		return
	}
	secevent.Record(c, secevent.Event{Type: secevent.IdentityLinked, Subject: userID, Provider: ident.Provider})
	// Fills the notification address if the account had none; the account's
	// name and avatar stay as they are.
	if err := db.RecordIdentitySignIn(userID, toDBIdentity(ident), ""); err != nil {
		logging.Ctx(c.Request.Context()).Errorf("auth: recording linked identity for %q: %v", logsafe.User(userID), err)
	}
	linkResult(c, "linked", ident.Provider)
}

// issueSession mints the session cookie. It writes an error response and
// returns false on failure.
func issueSession(c *gin.Context, userID, name, avatarURL, status string) bool {
	// The generation must be the live one: validation rejects any mismatch, so
	// minting with a swallowed error's zero value would issue a cookie that
	// never authenticates.
	tokenVersion, err := db.GetTokenVersion(userID)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("auth: failed to read token version for %q: %v (denying login)", logsafe.User(userID), err)
		authFailed(c, "auth_failed")
		return false
	}
	// The JWT's "email" claim carries the account key (user_id), a legacy
	// name; the notification address lives in the users table.
	tokenString, err := middleware.MintJWT(middleware.SessionAudience, name, userID, avatarURL, middleware.ResolveRole(userID), status, tokenVersion, middleware.SessionTTL)
	if err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to mint JWT"})
		return false
	}
	setSessionCookie(c, tokenString)
	return true
}

// pendingLinkHandler describes the identity waiting to be linked, for the
// "you already have an account" page.
func pendingLinkHandler(c *gin.Context) {
	token, _ := c.Cookie(pendingLinkCookie)
	pl, err := db.GetPendingLink(token)
	if err != nil || pl == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "no pending sign-in"})
		return
	}
	existing := []string{}
	if ids, err := db.ListIdentities(pl.TargetUserID); err == nil {
		for _, i := range ids {
			if lookupProvider(i.Provider) != nil {
				existing = append(existing, i.Provider)
			}
		}
	}
	// An account from before identities existed signs in with a provider
	// that can claim one.
	if len(existing) == 0 {
		for _, p := range providers {
			if _, ok := p.(AccountKeys); ok {
				existing = append(existing, p.Name())
			}
		}
	}
	c.JSON(http.StatusOK, gin.H{
		"provider":           pl.Identity.Provider,
		"email":              pl.Identity.Email,
		"existing_providers": existing,
	})
}

func cancelPendingLinkHandler(c *gin.Context) {
	if token, _ := c.Cookie(pendingLinkCookie); token != "" {
		db.DeletePendingLink(token)
	}
	setStrictCookie(c, pendingLinkCookie, "", -1, http.SameSiteLaxMode)
	c.Status(http.StatusNoContent)
}

// logoutHandler signs the browser out. The session cookie is SameSite=Strict,
// as for every other state-changing route, so a form on another site posting
// here arrives without it; only a request that carries the cookie clears it,
// and a cross-site POST signs no one out.
//
// The app posts with fetch and gets 204. The sign-out page's form gets a 303
// to the app.
func logoutHandler(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	if cookie, _ := c.Cookie("auth_token"); cookie != "" {
		// Logged only for a live browser session: a sign-out from an
		// expired or revoked one is not an event.
		if user := sessionUser(c); user != nil {
			secevent.Record(c, secevent.Event{Type: secevent.SignOut, Subject: user.Email})
		}
		setSessionCookie(c, "")
	}
	if c.ContentType() == "application/x-www-form-urlencoded" {
		c.Redirect(http.StatusSeeOther, validFrontendURL())
		return
	}
	c.Status(http.StatusNoContent)
}

// logoutPage asks for a click before signing out. The form posts to the URL
// the page was served from, so it works wherever the API is mounted.
const logoutPage = `<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="robots" content="noindex">
<title>Sign out</title>
<style>
body{font:16px/1.5 system-ui,sans-serif;margin:0;min-height:100vh;display:flex;align-items:center;justify-content:center;background:#faf8f5;color:#222}
main{text-align:center;padding:2rem}
button{font:inherit;padding:.5rem 1.25rem;border-radius:6px;border:1px solid #b45309;background:#b45309;color:#fff;cursor:pointer}
a{color:inherit;margin-left:1rem}
</style>
</head>
<body>
<main>
<p>Sign out of Amberglow on this browser?</p>
<form method="post"><button type="submit">Sign out</button><a href="%s">Cancel</a></form>
</main>
</body>
</html>
`

// logoutPageHandler answers a GET on the sign-out URL. It signs no one out.
func logoutPageHandler(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Data(http.StatusOK, "text/html; charset=utf-8", []byte(fmt.Sprintf(logoutPage, html.EscapeString(validFrontendURL()))))
}

func meHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	if user == nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "not authenticated"})
		return
	}
	displayName := db.GetDisplayName(user.Email)
	// A denied account sees the admin's reason on its "not approved" screen.
	denyReason := ""
	if user.Status == db.UserStatusRejected {
		if rec, err := db.GetUserByID(user.Email); err == nil && rec != nil {
			denyReason = rec.DenyReason
		}
	}
	resp := gin.H{
		// "email" is the account key (user_id), kept under its historical
		// name because clients use it as the account's identity. The
		// notification address is "account_email".
		"deny_reason": denyReason,
		"name":        user.Name,
		"email":       user.Email,
		"user_id":     user.Email,
		"avatar_url":  user.AvatarURL,
		// Resolved now rather than read from the token: the claim is minted
		// for 24 hours, and removing someone from ADMIN_USERS should take the
		// console away from them on their next page load, not tomorrow.
		"role": middleware.ResolveRole(user.Email),
		// One account, no sharing: the app hides what has no one to reach.
		"single_user":  middleware.SingleUser,
		"status":       user.Status,
		"display_name": displayName,
	}
	if acct, err := db.GetAccountEmail(user.Email); err == nil {
		resp["account_email"] = acct.Email
	}
	// Where the deployment asks accounts to accept its legal documents, the
	// app needs to know whether to show the consent screen.
	if ext.Consent != nil {
		for k, v := range ext.Consent.MeFields(user.Email) {
			resp[k] = v
		}
	}
	if ids, err := db.ListIdentities(user.Email); err == nil {
		names := make([]string, 0, len(ids))
		for _, i := range ids {
			names = append(names, i.Provider)
		}
		resp["providers"] = names
	}
	c.JSON(http.StatusOK, resp)
}

// tokenHandler returns a fresh long-lived JWT for MCP server authentication.
// The caller must already be authenticated (via cookie). The token it returns
// belongs to a different audience from the cookie (middleware.MCPAudience).
// mcpTokenTTL is the longest an MCP token lasts.
const mcpTokenTTL = 7 * 24 * time.Hour

func tokenHandler(c *gin.Context) {
	// A browser session only: no other credential may mint tokens.
	user := sessionUser(c)
	if user == nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "not authenticated"})
		return
	}
	// Mirror ApprovedRequired. Status and token version are re-read from the
	// database so a freshly approved user isn't blocked by a stale pending
	// cookie and the token carries the current session generation. Fail
	// closed rather than fall back to the caller's claims: this mints a
	// seven-day credential.
	status, tokenVersion, err := db.GetStatusAndTokenVersion(user.Email)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("auth: token mint blocked for %q: status lookup failed: %v", logsafe.User(user.Email), err)
		c.JSON(http.StatusUnauthorized, gin.H{"error": "not authenticated"})
		return
	}
	if !middleware.SameGeneration(c, user, tokenVersion) {
		setSessionCookie(c, "")
		c.JSON(http.StatusUnauthorized, gin.H{"error": "session has been revoked", "code": "session_revoked"})
		return
	}
	if status != db.UserStatusApproved {
		c.JSON(http.StatusForbidden, gin.H{"error": "account pending approval", "code": "pending_approval"})
		return
	}
	// Minted for the MCP audience and without a role: the token opens /mcp and
	// nothing else. It is not accepted as a session cookie, so it cannot reach
	// the REST API or the admin console, and it cannot mint its successor. It
	// lasts seven days, but no longer than the session that asked for it may
	// (SessionMaxAge from its sign-in).
	token, ttl, err := middleware.MintSessionBoundJWT(user, middleware.MCPAudience, "user", status, tokenVersion, mcpTokenTTL)
	if errors.Is(err, middleware.ErrSessionTooOld) {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "session has reached its maximum age; sign in again", "code": "session_expired"})
		return
	}
	if err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to mint token"})
		return
	}
	secevent.Record(c, secevent.Event{Type: secevent.MCPTokenIssued, Subject: user.Email, Detail: map[string]any{"ttl_hours": int(ttl / time.Hour)}})
	c.JSON(http.StatusOK, gin.H{"token": token})
}

// refreshStatusHandler re-reads the user's approval status from the database
// and, if it has changed, issues a fresh auth_token cookie with the updated
// status. This lets a pending user gain access immediately after an admin
// approves them without having to log out and log back in.
//
// The new cookie keeps the session's sign-in time, so renewing cannot keep a
// session (or a stolen cookie) alive past middleware.SessionMaxAge: after
// that the cookie is cleared and the person signs in again.
func refreshStatusHandler(c *gin.Context) {
	// A browser session only: no other credential may mint tokens.
	user := sessionUser(c)
	if user == nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "not authenticated"})
		return
	}

	currentStatus, tokenVersion, err := db.GetStatusAndTokenVersion(user.Email)
	if err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to fetch user status"})
		return
	}

	// A session revoked since Auth's cached check must not come out of
	// this with a cookie on the new generation.
	if !middleware.SameGeneration(c, user, tokenVersion) {
		setSessionCookie(c, "")
		c.JSON(http.StatusUnauthorized, gin.H{"error": "session has been revoked", "code": "session_revoked"})
		return
	}

	// Mint a fresh JWT with the current status from the database.
	tokenString, ttl, err := middleware.RenewSessionJWT(user, user.Role, currentStatus, tokenVersion)
	if errors.Is(err, middleware.ErrSessionTooOld) {
		setSessionCookie(c, "")
		c.JSON(http.StatusUnauthorized, gin.H{"error": "session expired; sign in again", "code": "session_expired"})
		return
	}
	if err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to mint token"})
		return
	}
	setSessionCookieFor(c, tokenString, ttl)
	c.JSON(http.StatusOK, gin.H{"status": currentStatus})
}

// revokeTokensHandler invalidates every credential previously issued to the
// caller: the browser session on all devices and any long-lived MCP tokens (by
// bumping their server-side token_version), plus every browser-extension key
// (deleted outright — they carry no claims, so a version bump alone would leave
// them working), and every bibliography feed link, for the same reason. It
// then clears the current session cookie so the caller is logged out here too;
// they can log back in for a fresh token.
func revokeTokensHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	if user == nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "not authenticated"})
		return
	}
	if err := db.BumpTokenVersion(user.Email); err != nil {
		logging.Ctx(c.Request.Context()).Errorf("auth: revoke tokens failed for %q: %v", logsafe.User(user.Email), err)
		secevent.Record(c, secevent.Event{Type: secevent.SessionsRevoked, Outcome: secevent.Failure, Subject: user.Email, Reason: "token_version"})
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to revoke tokens"})
		return
	}
	extRevoked, err := db.DeleteExtensionTokensForUser(user.Email)
	if err != nil {
		// The JWT generation is already bumped, so sessions and MCP tokens are
		// dead; report the failure rather than claiming a clean sweep.
		logging.Ctx(c.Request.Context()).Errorf("auth: revoke extension tokens failed for %q: %v", logsafe.User(user.Email), err)
		secevent.Record(c, secevent.Event{Type: secevent.SessionsRevoked, Outcome: secevent.Failure, Subject: user.Email, Reason: "extension_keys"})
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to revoke extension tokens"})
		return
	}
	// Bibliography feed links are credentials too, and like extension keys
	// they carry no version to bump.
	feedsRevoked, err := db.DeleteBibFeedsForUser(user.Email)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("auth: revoke bibliography feeds failed for %q: %v", logsafe.User(user.Email), err)
		secevent.Record(c, secevent.Event{Type: secevent.SessionsRevoked, Outcome: secevent.Failure, Subject: user.Email, Reason: "bib_feeds"})
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to revoke bibliography links"})
		return
	}
	// Connected MCP apps are pinned to the generation just bumped, so they
	// are already stopped; deleting them keeps settings from listing them.
	appsRevoked, err := db.DeleteMCPOAuthGrantsForUser(user.Email)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("auth: disconnect MCP apps failed for %q: %v", logsafe.User(user.Email), err)
		secevent.Record(c, secevent.Event{Type: secevent.SessionsRevoked, Outcome: secevent.Failure, Subject: user.Email, Reason: "mcp_apps"})
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to disconnect MCP apps"})
		return
	}
	secevent.Record(c, secevent.Event{Type: secevent.SessionsRevoked, Subject: user.Email, Detail: map[string]any{"extension_keys": extRevoked, "bib_feeds": feedsRevoked, "mcp_apps": appsRevoked}})
	setSessionCookie(c, "")
	c.JSON(http.StatusOK, gin.H{"status": "revoked", "extension_tokens_revoked": extRevoked, "bib_feeds_revoked": feedsRevoked, "mcp_apps_revoked": appsRevoked})
}

// browserBinding returns this browser's sign-in binding: a random value kept
// in the flow cookie and reused while it lasts, so sign-ins started in two
// tabs do not invalidate each other. The cookie's lifetime is renewed on
// every start, to cover the newest flow.
func browserBinding(c *gin.Context) (string, error) {
	binding, err := c.Cookie(flowCookie)
	if err != nil || len(binding) < 43 || len(binding) > 64 {
		if binding, err = generateState(); err != nil {
			return "", err
		}
	}
	setStrictCookie(c, flowCookie, binding, int(stateTTL/time.Second), http.SameSiteLaxMode)
	return binding, nil
}

// bindingTag is the part of the OAuth state that names the browser binding.
// A hash, so the binding itself never appears in a URL (or a provider's logs).
func bindingTag(binding string) string {
	sum := sha256.Sum256([]byte("techno-rag oauth flow binding\x00" + binding))
	return base64.RawURLEncoding.EncodeToString(sum[:16])
}

// stateBoundToBrowser reports whether state was issued to the browser making
// this request.
func stateBoundToBrowser(c *gin.Context, state string) bool {
	binding, err := c.Cookie(flowCookie)
	if err != nil || binding == "" {
		return false
	}
	i := strings.LastIndexByte(state, '.')
	if i < 0 {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(state[i+1:]), []byte(bindingTag(binding))) == 1
}

func generateState() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}
