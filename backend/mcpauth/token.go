package mcpauth

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/Jumpst3r/amberglow/backend/auth"
	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/logsafe"
	"github.com/Jumpst3r/amberglow/backend/middleware"
	"github.com/Jumpst3r/amberglow/backend/secevent"
)

// Indirections for tests.
var (
	timeNow     = time.Now
	timeNowUnix = func() int64 { return timeNow().Unix() }
)

func tokenError(c *gin.Context, status int, code, desc string) {
	c.JSON(status, gin.H{"error": code, "error_description": desc})
}

// tokenHandler is the token endpoint: the authorization_code grant, which
// turns an approved code into the first tokens, and the refresh_token grant,
// which the agent uses whenever its access token has run out.
func tokenHandler(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Header("Pragma", "no-cache")
	switch c.PostForm("grant_type") {
	case "authorization_code":
		exchangeCode(c)
	case "refresh_token":
		refresh(c)
	default:
		tokenError(c, http.StatusBadRequest, "unsupported_grant_type", "grant_type must be authorization_code or refresh_token")
	}
}

// validVerifier accepts a PKCE code verifier (RFC 7636 section 4.1).
func validVerifier(v string) bool {
	if len(v) < 43 || len(v) > 128 {
		return false
	}
	for _, r := range v {
		if !(r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '.' || r == '_' || r == '~') {
			return false
		}
	}
	return true
}

// pkceMatches checks a verifier against an S256 challenge.
func pkceMatches(verifier, challenge string) bool {
	sum := sha256.Sum256([]byte(verifier))
	return subtle.ConstantTimeCompare([]byte(base64.RawURLEncoding.EncodeToString(sum[:])), []byte(challenge)) == 1
}

func exchangeCode(c *gin.Context) {
	code := c.PostForm("code")
	verifier := c.PostForm("code_verifier")
	if code == "" || !validVerifier(verifier) {
		tokenError(c, http.StatusBadRequest, "invalid_request", "code and a valid code_verifier are required")
		return
	}
	r, err := db.ConsumeMCPOAuthCode(hashToken(code))
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("mcpauth: exchange code: %v", err)
		tokenError(c, http.StatusInternalServerError, "server_error", "")
		return
	}
	// The code is gone from here on, whatever the outcome: a failed attempt
	// cannot be retried with another verifier.
	if r == nil || r.ClientID != c.PostForm("client_id") || !pkceMatches(verifier, r.CodeChallenge) {
		tokenError(c, http.StatusBadRequest, "invalid_grant", "the code is invalid, expired or was already used")
		return
	}
	if ru := c.PostForm("redirect_uri"); ru != "" && ru != r.RedirectURI {
		tokenError(c, http.StatusBadRequest, "invalid_grant", "redirect_uri does not match the authorization request")
		return
	}
	if !validResource(r.Scope, c.PostForm("resource")) {
		tokenError(c, http.StatusBadRequest, "invalid_target", "this client's tokens are for "+resourcePath(r.Scope)+" only")
		return
	}
	status, tokenVersion, err := db.GetStatusAndTokenVersion(r.UserID)
	if err != nil || status != db.UserStatusApproved {
		tokenError(c, http.StatusBadRequest, "invalid_grant", "the account cannot be used right now")
		return
	}
	// Approved in a session that has since been signed out everywhere (or
	// revoked by an admin, or a changed owner password): the code went with it.
	if tokenVersion != r.TokenVersion {
		tokenError(c, http.StatusBadRequest, "invalid_grant", "the code is invalid, expired or was already used")
		return
	}

	refreshToken, err := randomToken(32)
	if err != nil {
		tokenError(c, http.StatusInternalServerError, "server_error", "")
		return
	}
	grantID := uuid.NewString()
	if err := db.CreateMCPOAuthGrant(grantID, r.UserID, r.ClientID, r.Scope, tokenVersion, hashToken(refreshToken)); err != nil {
		logging.Ctx(c.Request.Context()).Errorf("mcpauth: create grant for %q: %v", logsafe.User(r.UserID), err)
		tokenError(c, http.StatusInternalServerError, "server_error", "")
		return
	}
	respondTokens(c, grantID, r.UserID, r.Scope, status, tokenVersion, refreshToken)
}

func refresh(c *gin.Context) {
	presented := c.PostForm("refresh_token")
	if presented == "" {
		tokenError(c, http.StatusBadRequest, "invalid_request", "refresh_token is required")
		return
	}
	oldHash := hashToken(presented)
	l, err := db.LookupMCPRefreshToken(oldHash)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("mcpauth: refresh lookup: %v", err)
		tokenError(c, http.StatusInternalServerError, "server_error", "")
		return
	}
	invalid := func() {
		tokenError(c, http.StatusBadRequest, "invalid_grant", "the refresh token is invalid or has expired; sign in again")
	}
	if l == nil {
		invalid()
		return
	}
	// A public client must name itself; one that does must be the client the
	// token was issued to.
	if id := c.PostForm("client_id"); id != "" && id != l.ClientID {
		invalid()
		return
	}
	now := timeNow()
	if l.ReplacedAt != nil && now.Sub(*l.ReplacedAt) > RefreshReuseGrace {
		// A token already exchanged, presented again: someone else holds a
		// copy. End the grant, so neither copy works.
		_ = db.DeleteMCPOAuthGrantByID(l.GrantID)
		secevent.Record(c, secevent.Event{Type: secevent.MCPRefreshReused, Outcome: secevent.Failure, Subject: l.UserID, Target: l.ClientID})
		invalid()
		return
	}
	if l.GrantVersion != l.UserVersion || now.Sub(l.GrantCreated) > GrantMaxAge || now.Sub(l.LastUsedAt) > GrantIdleTimeout {
		_ = db.DeleteMCPOAuthGrantByID(l.GrantID)
		invalid()
		return
	}
	if l.UserStatus != db.UserStatusApproved {
		invalid()
		return
	}
	next, err := randomToken(32)
	if err != nil {
		tokenError(c, http.StatusInternalServerError, "server_error", "")
		return
	}
	if err := db.RotateMCPRefreshToken(l.GrantID, oldHash, hashToken(next), keepReplaced); err != nil {
		logging.Ctx(c.Request.Context()).Errorf("mcpauth: rotate refresh token: %v", err)
		tokenError(c, http.StatusInternalServerError, "server_error", "")
		return
	}
	respondTokens(c, l.GrantID, l.UserID, l.Scope, l.UserStatus, l.UserVersion, next)
}

// respondTokens mints the access token and answers with both tokens. The
// access token is a JWT for the grant's scope: for the MCP tools the one /mcp
// already accepts (middleware.MCPAudience), for the extension one only
// middleware.Auth accepts, as an extension principal
// (middleware.ExtensionOAuthAudience). Either is pinned to the account's
// token generation and names its grant (GrantTokenID), so that it is refused
// as soon as the app is disconnected.
func respondTokens(c *gin.Context, grantID, userID, scope, status string, tokenVersion int, refreshToken string) {
	name := userID
	if u, _ := db.GetUserByID(userID); u != nil && u.Username != "" {
		name = u.Username
	}
	audience := middleware.MCPAudience
	if scope == ExtensionScope {
		audience = middleware.ExtensionOAuthAudience
	}
	access, err := middleware.MintJWTWithID(audience, GrantTokenID(grantID), name, userID, db.AvatarURLFor(userID), "user", status, tokenVersion, AccessTokenTTL)
	if err != nil {
		_ = c.Error(err)
		tokenError(c, http.StatusInternalServerError, "server_error", "")
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"access_token":  access,
		"token_type":    "Bearer",
		"expires_in":    int(AccessTokenTTL / time.Second),
		"refresh_token": refreshToken,
		"scope":         scope,
	})
}

// revokeHandler is token revocation (RFC 7009): an agent signing out hands
// back its refresh token, which ends the grant. Access tokens expire on
// their own within the hour, or at once with their grant. The answer is the
// same whatever was sent.
func revokeHandler(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	if t := c.PostForm("token"); t != "" && c.PostForm("token_type_hint") != "access_token" {
		if l, err := db.LookupMCPRefreshToken(hashToken(t)); err == nil && l != nil {
			if id := c.PostForm("client_id"); id == "" || id == l.ClientID {
				_ = db.DeleteMCPOAuthGrantByID(l.GrantID)
				secevent.Record(c, secevent.Event{Type: secevent.MCPAppRevoked, Subject: l.UserID, Target: l.ClientID, Detail: map[string]any{"by": "client"}})
			}
		}
	}
	c.Status(http.StatusOK)
}

// listAppsHandler lists the account's connected apps for settings: the
// agents (scope=mcp, the default) or the browsers the extension signed in
// from (scope=extension).
func listAppsHandler(c *gin.Context) {
	user := auth.SessionUser(c)
	if user == nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "not authenticated"})
		return
	}
	scope := c.DefaultQuery("scope", Scope)
	if scope != Scope && scope != ExtensionScope {
		c.JSON(http.StatusBadRequest, gin.H{"error": `scope must be "mcp" or "extension"`})
		return
	}
	apps, err := db.ListMCPOAuthGrants(user.Email, scope)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("mcpauth: list apps: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list connected apps"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"apps": apps, "idle_days": int(GrantIdleTimeout.Hours() / 24), "max_days": int(GrantMaxAge.Hours() / 24)})
}

// revokeAppHandler disconnects one of the account's apps: its tokens stop
// working at once.
func revokeAppHandler(c *gin.Context) {
	user := auth.SessionUser(c)
	if user == nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "not authenticated"})
		return
	}
	id := c.Param("id")
	if err := db.DeleteMCPOAuthGrant(id, user.Email); err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "connected app not found"})
		return
	}
	secevent.Record(c, secevent.Event{Type: secevent.MCPAppRevoked, Subject: user.Email, Target: id})
	c.JSON(http.StatusOK, gin.H{"ok": true})
}
