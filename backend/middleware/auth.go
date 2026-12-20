package middleware

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"

	"github.com/Jumpst3r/amberglow/backend/aiusage"
	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/ext"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/logsafe"
)

// ExtensionTokenPrefix marks tokens issued for the browser extension. They are
// stored hashed in the extension_tokens table and looked up on every request.
const ExtensionTokenPrefix = "ext_"

// HashExtensionToken returns the storage form of an extension token (hex sha256).
func HashExtensionToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// jwtIssuer and the audiences below are legacy names kept so existing tokens
// stay valid.
const jwtIssuer = "techno-rag"

// A JWT is minted for exactly one audience, and each verifier accepts exactly
// one, so a token handed to an MCP agent can never act as a browser session.
const (
	// SessionAudience marks the auth_token cookie. Only Auth() accepts it.
	SessionAudience = "techno-rag"
	// MCPAudience marks a token minted for an MCP agent. Only the /mcp
	// endpoint accepts it; it is never valid as a session cookie.
	MCPAudience = "techno-rag-mcp"
	// ExtensionOAuthAudience marks the access token the browser extension
	// gets by signing in (package mcpauth, scope OAuthScopeExtension). Only
	// Auth() accepts it, in the Authorization header, and only as an
	// extension principal that ExtensionScopeGuard confines.
	ExtensionOAuthAudience = "amberglow-extension"
)

// OAuth scopes the authorization server (package mcpauth) grants. A client
// gets exactly one, decided by which client it is, never by what it asks for.
const (
	// OAuthScopeMCP is the MCP tools, as the person: what an agent that
	// registered itself is granted.
	OAuthScopeMCP = "mcp"
	// OAuthScopeExtension is the browser extension's job:
	// DefaultExtensionScopes, as the setup keys it used to take carried.
	OAuthScopeExtension = "extension"
)

// oauthGrantTokenPrefix starts the token ID (jti) of an access token issued
// under an OAuth grant.
const oauthGrantTokenPrefix = "mcpgrant:"

// OAuthGrantTokenID is the token ID an access token of grant id carries.
func OAuthGrantTokenID(grantID string) string { return oauthGrantTokenPrefix + grantID }

// OAuthGrantOfToken returns the grant an access token was issued under, from
// its token ID; ok is false for a token that names no grant (one minted by
// hand on the MCP page). A token ID with the prefix and nothing after it
// names the empty grant, which no lookup finds: it fails closed.
func OAuthGrantOfToken(jti string) (grantID string, ok bool) {
	if !strings.HasPrefix(jti, oauthGrantTokenPrefix) {
		return "", false
	}
	return strings.TrimPrefix(jti, oauthGrantTokenPrefix), true
}

// ParseJWT verifies a token's signature, issuer, expiry and audience and
// returns its claims. audience must be SessionAudience or MCPAudience: a
// token minted for one is rejected when presented as the other.
func ParseJWT(tokenString, audience string) (*UserClaims, error) {
	secret := os.Getenv("JWT_SECRET")
	token, err := jwt.ParseWithClaims(tokenString, &UserClaims{}, func(t *jwt.Token) (interface{}, error) {
		return []byte(secret), nil
	},
		jwt.WithValidMethods([]string{"HS256"}),
		jwt.WithIssuer(jwtIssuer),
		jwt.WithAudience(audience),
		jwt.WithExpirationRequired(),
	)
	if err != nil {
		return nil, err
	}
	claims, ok := token.Claims.(*UserClaims)
	if !ok || !token.Valid {
		return nil, errors.New("invalid token claims")
	}
	// WithAudience passes a token that lists the wanted audience among
	// several. Tokens here carry exactly one, so anything else is refused
	// rather than read as valid for both classes.
	if len(claims.Audience) != 1 {
		return nil, errors.New("token must carry exactly one audience")
	}
	return claims, nil
}

type UserClaims struct {
	Name      string `json:"name"`
	Email     string `json:"email"`
	AvatarURL string `json:"avatar_url"`
	Role      string `json:"role"`
	Status    string `json:"status"`
	// TokenVersion pins the token to the user's token_version at mint time.
	// A "revoke all sessions" action bumps that counter server-side, so any
	// token carrying an older value is rejected on validation.
	TokenVersion int `json:"tv"`
	// AuthTime is when the person signed in. Renewing a session
	// (RenewSessionJWT) carries it over unchanged, so no chain of renewals
	// outlives SessionMaxAge. Tokens minted before it existed lack it; see
	// SessionStart.
	AuthTime *jwt.NumericDate `json:"auth_time,omitempty"`
	jwt.RegisteredClaims
}

// SessionTTL is how long one session token is valid; renewing it mints
// another, up to SessionMaxAge after sign-in.
const SessionTTL = 24 * time.Hour

// DefaultSessionMaxAge bounds a browser session when SESSION_MAX_AGE_DAYS is
// unset: after this long since signing in, the person signs in again however
// often the session was renewed.
const DefaultSessionMaxAge = 30 * 24 * time.Hour

// SessionMaxAge reads SESSION_MAX_AGE_DAYS (whole days, at least 1), or
// DefaultSessionMaxAge when it is unset or not a positive number
// (SessionMaxAgeProblem says which).
func SessionMaxAge() time.Duration {
	if d, ok := parseSessionMaxAge(os.Getenv("SESSION_MAX_AGE_DAYS")); ok {
		return d
	}
	return DefaultSessionMaxAge
}

// SessionMaxAgeProblem describes an unusable SESSION_MAX_AGE_DAYS, for the
// startup log; "" when it is unset or valid.
func SessionMaxAgeProblem() string {
	v := os.Getenv("SESSION_MAX_AGE_DAYS")
	if _, ok := parseSessionMaxAge(v); ok || strings.TrimSpace(v) == "" {
		return ""
	}
	return fmt.Sprintf("SESSION_MAX_AGE_DAYS=%q is not a whole number of days between 1 and 3650; using %d days", v, int(DefaultSessionMaxAge/(24*time.Hour)))
}

func parseSessionMaxAge(v string) (time.Duration, bool) {
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil || n < 1 || n > 3650 {
		return 0, false
	}
	return time.Duration(n) * 24 * time.Hour, true
}

// SessionStart is when the session these claims belong to began: the
// auth_time claim, or for a token minted before that claim existed, its
// issue time. Such a token was minted at most SessionTTL ago, so sessions
// open when the claim was introduced run for SessionMaxAge from their last
// renewal rather than ending at once.
func (c *UserClaims) SessionStart() time.Time {
	if c.AuthTime != nil {
		return c.AuthTime.Time
	}
	if c.IssuedAt != nil {
		return c.IssuedAt.Time
	}
	return time.Time{}
}

// LiveUntil is when these session claims stop being accepted: the token's
// expiry or the end of its session's SessionMaxAge, whichever comes first.
// Zero when neither is known. A long-lived connection opened with them
// (a stream, a socket) should end then; the client reconnects with its
// renewed cookie.
func (c *UserClaims) LiveUntil() time.Time {
	var until time.Time
	if c.ExpiresAt != nil {
		until = c.ExpiresAt.Time
	}
	if start := c.SessionStart(); !start.IsZero() {
		if end := start.Add(SessionMaxAge()); until.IsZero() || end.Before(until) {
			until = end
		}
	}
	return until
}

// ErrSessionTooOld refuses to renew a session that has reached SessionMaxAge.
var ErrSessionTooOld = errors.New("session has reached its maximum age; sign in again")

// sessionWithinMaxAge reports whether a session that began at start may still
// be used at now.
func sessionWithinMaxAge(start, now time.Time) bool {
	return !start.IsZero() && now.Before(start.Add(SessionMaxAge()))
}

// RenewSessionJWT mints the successor of a session token with the account's
// current status and token generation. It keeps the original sign-in time,
// and the new token expires no later than SessionMaxAge after it; a session
// already that old gets ErrSessionTooOld. It returns the token and its
// lifetime, for the cookie.
func RenewSessionJWT(old *UserClaims, role, status string, tokenVersion int) (string, time.Duration, error) {
	start := old.SessionStart()
	now := time.Now()
	if !sessionWithinMaxAge(start, now) {
		return "", 0, ErrSessionTooOld
	}
	ttl := SessionTTL
	if left := start.Add(SessionMaxAge()).Sub(now); left < ttl {
		ttl = left
	}
	tok, err := mintJWT(SessionAudience, old.Name, old.Email, old.AvatarURL, role, status, tokenVersion, start, now, ttl)
	return tok, ttl, err
}

// MintSessionBoundJWT mints a token for another audience from a session: it
// keeps the session's sign-in time and expires within maxTTL, and no later
// than the session's own SessionMaxAge, so it cannot outlive the session it
// came from. A session already that old gets ErrSessionTooOld. It returns the
// token and its lifetime.
func MintSessionBoundJWT(session *UserClaims, audience, role, status string, tokenVersion int, maxTTL time.Duration) (string, time.Duration, error) {
	start := session.SessionStart()
	now := time.Now()
	if !sessionWithinMaxAge(start, now) {
		return "", 0, ErrSessionTooOld
	}
	ttl := maxTTL
	if left := start.Add(SessionMaxAge()).Sub(now); left < ttl {
		ttl = left
	}
	tok, err := mintJWT(audience, session.Name, session.Email, session.AvatarURL, role, status, tokenVersion, start, now, ttl)
	return tok, ttl, err
}

const userClaimsKey = "user"

// ExtensionAuth describes a request authenticated by a browser-extension
// credential rather than a session cookie: a pasted key (TokenID) or the
// access token of a sign-in from the extension (GrantID). Exactly one is set.
type ExtensionAuth struct {
	TokenID string
	GrantID string
	Scopes  []string
}

const extensionAuthKey = "extension_auth"

// GetExtensionAuth returns the extension-token details for this request, or nil
// when the caller authenticated some other way (or not at all).
func GetExtensionAuth(c *gin.Context) *ExtensionAuth {
	v, exists := c.Get(extensionAuthKey)
	if !exists {
		return nil
	}
	ext, ok := v.(*ExtensionAuth)
	if !ok {
		return nil
	}
	return ext
}

// SameGeneration reports whether the credential of this request still
// belongs to the account's current token generation, given the token_version
// just read from the database (uncached). A route that mints a new credential
// or renews a session must check it: Auth compares the token against a
// per-replica cache (db.GetStatusAndTokenVersionCached), so for a few seconds
// after a revocation on another replica a revoked token still passes Auth,
// and a route that copied the current version into a new credential would
// carry it across the revocation. An extension key is resolved against the
// row with no cache (db.LookupExtensionToken), so it is current.
func SameGeneration(c *gin.Context, user *UserClaims, dbVersion int) bool {
	if GetExtensionAuth(c) != nil {
		return true
	}
	return user != nil && user.TokenVersion == dbVersion
}

// Auth is a middleware that extracts and validates the JWT from the auth_token cookie.
// It does NOT abort on failure — routes decide whether to require authentication.
func Auth() gin.HandlerFunc {
	return func(c *gin.Context) {
		// Browser extension: Authorization: Bearer ext_<token>. Looked up
		// against the extension_tokens table (hashed) and resolved to a user.
		if hdr := c.GetHeader("Authorization"); strings.HasPrefix(hdr, "Bearer "+ExtensionTokenPrefix) {
			raw := strings.TrimPrefix(hdr, "Bearer ")
			ext, err := db.LookupExtensionTokenIfExists(HashExtensionToken(raw))
			if err == nil && ext != nil {
				userID := ext.UserID
				name := userID
				if u, _ := db.GetUserByID(userID); u != nil {
					name = u.Username
				}
				// Status comes from the same row the token was resolved
				// against, so a suspended or deleted account's key cannot
				// fall back to approved access.
				c.Set(userClaimsKey, &UserClaims{
					Name:   name,
					Email:  userID,
					Role:   ResolveRole(userID),
					Status: ext.Status,
				})
				c.Request = c.Request.WithContext(logging.WithUser(c.Request.Context(), userID))
				// ExtensionScopeGuard reads this to confine the request to the
				// allowlisted routes; without it an extension key would be
				// indistinguishable from a full session.
				c.Set(extensionAuthKey, &ExtensionAuth{
					TokenID: ext.ID,
					Scopes:  ext.Scopes,
				})
				c.Next()
				return
			}
		}

		// Browser extension signed in through OAuth: a short-lived access
		// token for ExtensionOAuthAudience that names its grant.
		if hdr := c.GetHeader("Authorization"); strings.HasPrefix(hdr, "Bearer ") && !strings.HasPrefix(hdr, "Bearer "+ExtensionTokenPrefix) {
			if claims, ext := extensionOAuthPrincipal(strings.TrimPrefix(hdr, "Bearer ")); claims != nil {
				c.Set(userClaimsKey, claims)
				c.Request = c.Request.WithContext(logging.WithUser(c.Request.Context(), claims.Email))
				c.Set(extensionAuthKey, ext)
				c.Next()
				return
			}
		}

		cookie, err := c.Cookie("auth_token")
		if err != nil || cookie == "" {
			c.Next()
			return
		}

		// Session audience only: a token minted for an MCP agent is not a
		// session, however it reaches this cookie.
		claims, err := ParseJWT(cookie, SessionAudience)
		if err != nil {
			c.Next()
			return
		}
		// A session ends SessionMaxAge after sign-in, however it was
		// renewed. Renewal already caps each token's expiry; this also ends
		// sessions at once when the maximum is lowered.
		if !sessionWithinMaxAge(claims.SessionStart(), time.Now()) {
			c.Next()
			return
		}

		// A valid signature is not enough: the account must still exist and
		// still be on this token generation. The lookup fails closed, so a
		// deleted account (db.ErrUserNotFound) loses access at once. It is
		// cached for a few seconds per process (see db.sessionStateTTL) so a
		// page load's burst of requests shares one lookup.
		status, tv, err := db.GetStatusAndTokenVersionCached(claims.Email)
		if err != nil || tv != claims.TokenVersion {
			c.Next()
			return
		}
		// Status is read from the row rather than trusted from the claim,
		// so an account that loses approval after its token was minted
		// loses access now instead of at expiry.
		claims.Status = status
		// Likewise the role: ADMIN_USERS is the source of truth, and a
		// 24-hour claim must not keep someone an admin after removal.
		claims.Role = ResolveRole(claims.Email)
		c.Set(userClaimsKey, claims)
		c.Request = c.Request.WithContext(logging.WithUser(c.Request.Context(), claims.Email))
		// Feeds the admin console's activity columns. Only approved use
		// counts. Throttled and asynchronous; see db.TouchUserLastSeen.
		if status == db.UserStatusApproved {
			db.TouchUserLastSeen(claims.Email)
		}
		c.Next()
	}
}

// extensionOAuthPrincipal resolves the access token of an extension that
// signed in through OAuth, or returns nils. A valid signature is not enough:
// the grant it names must still exist, belong to the token's account and
// carry the extension scope, and the account must still be on the grant's
// token generation. All of it is read uncached, as an extension key is, so
// disconnecting the browser or signing out everywhere ends the token at once
// on every replica (SameGeneration relies on this).
func extensionOAuthPrincipal(raw string) (*UserClaims, *ExtensionAuth) {
	claims, err := ParseJWT(raw, ExtensionOAuthAudience)
	if err != nil {
		return nil, nil
	}
	grantID, ok := OAuthGrantOfToken(claims.ID)
	if !ok {
		return nil, nil
	}
	g, err := db.LookupOAuthGrantAccess(grantID)
	if err != nil || g == nil || g.UserID != claims.Email || g.Scope != OAuthScopeExtension {
		return nil, nil
	}
	if g.GrantVersion != g.UserVersion || g.UserVersion != claims.TokenVersion {
		return nil, nil
	}
	name := g.UserID
	if u, _ := db.GetUserByID(g.UserID); u != nil {
		name = u.Username
	}
	return &UserClaims{
			Name:   name,
			Email:  g.UserID,
			Role:   ResolveRole(g.UserID),
			Status: g.UserStatus,
		}, &ExtensionAuth{
			GrantID: grantID,
			// Copied, so that no request can change the shared list.
			Scopes: append([]string(nil), DefaultExtensionScopes...),
		}
}

// GetUser returns the authenticated user's claims, or nil if not authenticated.
func GetUser(c *gin.Context) *UserClaims {
	v, exists := c.Get(userClaimsKey)
	if !exists {
		return nil
	}
	claims, ok := v.(*UserClaims)
	if !ok {
		return nil
	}
	return claims
}

// MintJWT creates a signed JWT containing the user's profile info, valid for
// one audience (SessionAudience or MCPAudience) only.
// The token expires after the given duration. tokenVersion pins the token to
// the user's current session generation so it can be revoked server-side.
// The token records now as the sign-in time (auth_time); renew a session with
// RenewSessionJWT instead, which keeps the original one.
func MintJWT(audience, name, email, avatarURL, role, status string, tokenVersion int, expiry time.Duration) (string, error) {
	now := time.Now()
	return mintJWT(audience, name, email, avatarURL, role, status, tokenVersion, now, now, expiry)
}

// MintJWTWithID is MintJWT for a token that carries a token ID (jti), which
// its verifier can look up: an MCP access token names the OAuth grant it was
// issued under, so disconnecting the app ends it at once.
func MintJWTWithID(audience, id, name, email, avatarURL, role, status string, tokenVersion int, expiry time.Duration) (string, error) {
	now := time.Now()
	return mintJWTWithID(audience, id, name, email, avatarURL, role, status, tokenVersion, now, now, expiry)
}

func mintJWT(audience, name, email, avatarURL, role, status string, tokenVersion int, authTime, now time.Time, expiry time.Duration) (string, error) {
	return mintJWTWithID(audience, "", name, email, avatarURL, role, status, tokenVersion, authTime, now, expiry)
}

func mintJWTWithID(audience, id, name, email, avatarURL, role, status string, tokenVersion int, authTime, now time.Time, expiry time.Duration) (string, error) {
	secret := os.Getenv("JWT_SECRET")
	claims := UserClaims{
		Name:         name,
		Email:        email,
		AvatarURL:    strings.TrimSpace(avatarURL),
		Role:         role,
		Status:       status,
		TokenVersion: tokenVersion,
		AuthTime:     jwt.NewNumericDate(authTime),
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    jwtIssuer,
			Audience:  jwt.ClaimStrings{audience},
			Subject:   email,
			ID:        id,
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(expiry)),
		},
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return token.SignedString([]byte(secret))
}

// MinJWTSecretBytes is the shortest JWT_SECRET that is not reported as weak.
// Every session, MCP token, unsubscribe link and upload ticket is signed with
// it (HMAC-SHA256), so a short one can be guessed offline from any token and
// used to forge an admin session.
const MinJWTSecretBytes = 32

// JWTSecretProblem describes a JWT_SECRET shorter than MinJWTSecretBytes, for
// the startup log; "" when it is long enough. It never includes the secret.
func JWTSecretProblem() string {
	n := len(os.Getenv("JWT_SECRET"))
	if n >= MinJWTSecretBytes {
		return ""
	}
	return fmt.Sprintf("JWT_SECRET is %d bytes; use at least %d random bytes (e.g. `openssl rand -base64 32`). "+
		"A short secret can be guessed offline from any session token and used to sign in as anyone, admins included. "+
		"Changing it signs everyone out once.", n, MinJWTSecretBytes)
}

// granted holds the accounts that are admins whatever ADMIN_USERS says, for
// the life of the process: the single user of a password install. Accounts
// that are admins by a sign-in identity or a verified address are resolved
// from the database on each check instead (ResolveRole), so that unlinking
// the identity, losing the address or deleting the account ends it.
//
// briefly holds the accounts a sign-in just showed to be admins, until the
// database lookups, cached for adminIdentityTTL, see them too: an account
// being created is an admin before its identity row exists.
var (
	grantedMu sync.RWMutex
	granted   = map[string]bool{}
	briefly   = map[string]time.Time{}
)

// GrantAdmin makes an account an admin for the life of the process. Only for
// an account no sign-in identity stands behind: the password install's owner.
func GrantAdmin(userID string) {
	grantedMu.Lock()
	granted[userID] = true
	grantedMu.Unlock()
}

// GrantAdminBriefly makes an account an admin for adminIdentityTTL, for a
// sign-in by an identity or a verified address that ADMIN_USERS or
// ADMIN_EMAILS lists. It also drops the cached lookups, so they see the
// sign-in's identity row as soon as it is written.
func GrantAdminBriefly(userID string) {
	grantedMu.Lock()
	briefly[userID] = time.Now().Add(adminIdentityTTL)
	grantedMu.Unlock()
	ForgetAdminLookups()
}

// ForgetAdmin ends a brief grant to userID and drops the cached lookups,
// when its account is deleted or one of its identities unlinked.
func ForgetAdmin(userID string) {
	grantedMu.Lock()
	delete(briefly, userID)
	grantedMu.Unlock()
	ForgetAdminLookups()
}

func isGranted(userID string) bool {
	grantedMu.RLock()
	defer grantedMu.RUnlock()
	if granted[userID] {
		return true
	}
	until, ok := briefly[userID]
	return ok && time.Now().Before(until)
}

func init() {
	// Administrators are never limited by AI credits, wherever this process
	// knows them as such.
	aiusage.Exempt = func(userID string) bool { return ResolveRole(userID) == "admin" }
}

// AuthRequired aborts with 401 if the user is not authenticated.
func AuthRequired() gin.HandlerFunc {
	return func(c *gin.Context) {
		if GetUser(c) == nil {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "authentication required"})
			return
		}
		c.Next()
	}
}

// AdminRequired aborts with 403 if the user is not an admin.
// The role is re-resolved from the ADMIN_USERS env var on every request so that
// removing a user from the list takes effect immediately (without waiting for
// JWT expiry).
func AdminRequired() gin.HandlerFunc {
	return func(c *gin.Context) {
		user := GetUser(c)
		if user == nil {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "admin access required"})
			return
		}
		if ResolveRole(user.Email) != "admin" {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "admin access required"})
			return
		}
		c.Next()
	}
}

// ApprovedRequired aborts with 403 unless the authenticated user's account is
// approved. It must be used after AuthRequired so that the user context is
// guaranteed to be set.
//
// The check is an allowlist, not a "reject pending" test: any status that is
// not exactly "approved" (a value added later, a row edited by hand) denies.
func ApprovedRequired() gin.HandlerFunc {
	return func(c *gin.Context) {
		user := GetUser(c)
		if user == nil {
			// Unauthenticated: AuthRequired owns the 401 for routes that need one.
			c.Next()
			return
		}
		if user.Status == db.UserStatusApproved {
			if consentBlocks(c, user.Email) {
				return
			}
			c.Next()
			return
		}
		if user.Status == db.UserStatusPending {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{
				"error": "account pending approval",
				"code":  "pending_approval",
			})
			return
		}
		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{
			"error": "account is not active",
			"code":  "account_inactive",
		})
	}
}

// consentExemptRoutes stay reachable while an account has not accepted the
// current Terms: taking your data with you, or closing the account, must not
// depend on agreeing to new terms first.
var consentExemptRoutes = map[string]bool{
	"GET /api/user/export":     true,
	"DELETE /api/user/account": true,
}

// consentBlocks refuses the request, and reports true, while the deployment's
// consent gate (ext.Consent) holds the account back. The app shows the
// consent screen on this code. It fails closed: an account whose consent
// cannot be confirmed gets no access. Without a gate nothing is blocked.
func consentBlocks(c *gin.Context, userID string) bool {
	if ext.Consent == nil || db.DB == nil {
		// No gate, or no database at all (only handler unit tests run like
		// this).
		return false
	}
	if consentExemptRoutes[c.Request.Method+" "+c.FullPath()] {
		return false
	}
	outstanding, err := ext.Consent.Outstanding(userID)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("consent check for %s: %v", logsafe.User(userID), err)
		c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{"error": "could not confirm your account's status"})
		return true
	}
	if outstanding {
		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{
			"error": "accept the current Terms of Use and Privacy Policy to continue",
			"code":  "consent_required",
		})
		return true
	}
	return false
}

// SingleUser is set at startup when the install has one account and no
// OAuth providers (auth/password.go). Sharing with other people is off then.
var SingleUser bool

// SharingAllowed refuses the request when the install is single-user: there
// is no one to share a collection with, and a local install has no business
// publishing links to its library.
func SharingAllowed() gin.HandlerFunc {
	return func(c *gin.Context) {
		if SingleUser {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{
				"error": "sharing is off on a single-user install",
				"code":  "sharing_disabled",
			})
			return
		}
		c.Next()
	}
}
