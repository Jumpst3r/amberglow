package middleware

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"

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

const jwtIssuer = "techno-rag"

// A JWT is minted for exactly one audience, and each verifier accepts exactly
// one. The browser session and the token handed to an MCP agent used to share
// an audience, which made the agent token a full session: set as the
// auth_token cookie it opened every REST route, the admin console included,
// and it could mint its own replacements forever.
const (
	// SessionAudience marks the auth_token cookie. Only Auth() accepts it.
	SessionAudience = "techno-rag"
	// MCPAudience marks a token minted for an MCP agent. Only the /mcp
	// endpoint accepts it; it is never valid as a session cookie.
	MCPAudience = "techno-rag-mcp"
)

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
	jwt.RegisteredClaims
}

const userClaimsKey = "user"

// ExtensionAuth describes a request authenticated by a browser-extension token
// rather than a session cookie or JWT.
type ExtensionAuth struct {
	TokenID string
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
				// against. It used to be a second query that fell back to
				// "approved" on error, which handed a deleted or suspended
				// account's key full approved access (TR-001).
				c.Set(userClaimsKey, &UserClaims{
					Name:   name,
					Email:  userID,
					Role:   ResolveRole(userID),
					Status: ext.Status,
				})
				c.Request = c.Request.WithContext(logging.WithUser(c.Request.Context(), userID))
				// Marks the principal as extension-authenticated. ExtensionScopeGuard
				// reads it to confine the request to the allowlisted routes; without
				// it an extension key would be indistinguishable from a full session.
				c.Set(extensionAuthKey, &ExtensionAuth{
					TokenID: ext.ID,
					Scopes:  ext.Scopes,
				})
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

		// A valid signature is not enough: the account must still exist and
		// still be on this token generation. The lookup fails closed, which
		// covers db.ErrUserNotFound — accepting that error is what kept
		// JWTs alive after account deletion (TR-001) — and costs nothing on
		// a Postgres outage, since no handler could serve the request then
		// either.
		// Cached for a few seconds per replica (see db.sessionStateTTL):
		// a page load's burst of requests shares one lookup.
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
		// Feeds the activity columns and engagement metrics in the admin
		// console. Only approved use counts. Throttled and asynchronous;
		// see db.TouchUserLastSeen.
		if status == db.UserStatusApproved {
			db.TouchUserLastSeen(claims.Email)
		}
		c.Next()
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
func MintJWT(audience, name, email, avatarURL, role, status string, tokenVersion int, expiry time.Duration) (string, error) {
	secret := os.Getenv("JWT_SECRET")
	now := time.Now()
	claims := UserClaims{
		Name:         name,
		Email:        email,
		AvatarURL:    strings.TrimSpace(avatarURL),
		Role:         role,
		Status:       status,
		TokenVersion: tokenVersion,
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    jwtIssuer,
			Audience:  jwt.ClaimStrings{audience},
			Subject:   email,
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(expiry)),
		},
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return token.SignedString([]byte(secret))
}

// granted holds accounts that are admins whatever ADMIN_USERS says: the
// single user of a password install, accounts whose verified email is listed
// in ADMIN_EMAILS.
var (
	grantedMu sync.RWMutex
	granted   = map[string]bool{}
)

// GrantAdmin makes an account an admin for the life of the process.
func GrantAdmin(userID string) {
	grantedMu.Lock()
	granted[userID] = true
	grantedMu.Unlock()
}

func isGranted(userID string) bool {
	grantedMu.RLock()
	defer grantedMu.RUnlock()
	return granted[userID]
}

// ResolveRole returns "admin" if the username matches a known admin, otherwise "user".
// Admins are the accounts listed in ADMIN_USERS (comma-separated account keys)
// and those granted with GrantAdmin. With neither, no one is an admin.
func ResolveRole(username string) string {
	if strings.TrimSpace(username) == "" {
		return "user"
	}
	if isGranted(username) {
		return "admin"
	}
	adminList := os.Getenv("ADMIN_USERS")
	for _, admin := range strings.Split(adminList, ",") {
		if strings.TrimSpace(admin) == username {
			return "admin"
		}
	}
	return "user"
}

// AdminUsernames lists the admins (ADMIN_USERS and GrantAdmin), for
// addressing admin notifications.
func AdminUsernames() []string {
	adminList := os.Getenv("ADMIN_USERS")
	var out []string
	grantedMu.RLock()
	for id := range granted {
		out = append(out, id)
	}
	grantedMu.RUnlock()
	for _, a := range strings.Split(adminList, ",") {
		if a = strings.TrimSpace(a); a != "" {
			out = append(out, a)
		}
	}
	return out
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
// not exactly "approved" — a value added later, a row mangled by hand — must
// deny rather than default to access (TR-001).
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
