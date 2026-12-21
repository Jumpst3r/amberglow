package mcpserver

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/ext"
	"github.com/Jumpst3r/amberglow/backend/mcpauth"
	"github.com/Jumpst3r/amberglow/backend/middleware"
)

type contextKey string

const userClaimsCtxKey contextKey = "mcp_user"

// sessionIdleTimeout closes an MCP session nobody has used for this long. A
// client whose session is gone gets 404 and starts a new one.
const sessionIdleTimeout = time.Hour

// Handler returns an http.Handler that serves the MCP Streamable HTTP endpoint
// with JWT bearer token authentication.
func Handler() http.Handler {
	server := mcp.NewServer(
		&mcp.Implementation{Name: "amberglow", Version: "1.0.0"},
		nil,
	)

	registerTools(server)
	// Charged before any tool runs, so an agent loop cannot spend the
	// account's parser and model budget without limit.
	server.AddReceivingMiddleware(rateLimitMiddleware)

	mcpHandler := mcp.NewStreamableHTTPHandler(
		func(r *http.Request) *mcp.Server { return server },
		&mcp.StreamableHTTPOptions{SessionTimeout: sessionIdleTimeout},
	)

	return jwtAuthMiddleware(bindSessionUser(mcpHandler))
}

// bindSessionUser tells the SDK which account the request is authenticated
// as. The SDK records it when a session is created and refuses any later
// request on that session from another account ("session user mismatch").
// Without it a session stays usable with any valid token, and its tools keep
// running as the account that opened it: the SDK runs every call of a session
// on the context of the request that created it, so userFromContext returns
// that account. jwtAuthMiddleware has already checked the token and put its
// claims in the context; this only hands them to the SDK.
func bindSessionUser(next http.Handler) http.Handler {
	verify := func(ctx context.Context, _ string, _ *http.Request) (*auth.TokenInfo, error) {
		claims := userFromContext(ctx)
		if claims == nil || claims.Email == "" {
			return nil, auth.ErrInvalidToken
		}
		info := &auth.TokenInfo{UserID: claims.Email}
		if claims.ExpiresAt != nil {
			info.Expiration = claims.ExpiresAt.Time
		}
		return info, nil
	}
	return auth.RequireBearerToken(verify, &auth.RequireBearerTokenOptions{AllowMissingExpiration: true})(next)
}

// jwtAuthMiddleware validates the Authorization: Bearer <jwt> header and
// stores the *middleware.UserClaims in the request context.
func jwtAuthMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authHeader := r.Header.Get("Authorization")
		if !strings.HasPrefix(authHeader, "Bearer ") {
			// The challenge names the resource metadata, which leads an
			// MCP client to sign-in in the browser (package mcpauth).
			mcpauth.WWWAuthenticate(w, r, false)
			http.Error(w, `{"error":"missing or invalid Authorization header"}`, http.StatusUnauthorized)
			return
		}
		tokenStr := strings.TrimPrefix(authHeader, "Bearer ")

		// MCP audience only. A browser session cookie's JWT is not accepted
		// here, and an MCP token is not accepted as a session (middleware.Auth).
		claims, err := middleware.ParseJWT(tokenStr, middleware.MCPAudience)
		if err != nil {
			// invalid_token: an OAuth client refreshes its token or signs in
			// again; a token pasted by hand has run out and needs replacing.
			mcpauth.WWWAuthenticate(w, r, true)
			http.Error(w, `{"error":"invalid or expired token","hint":"`+expiredHint+`"}`, http.StatusUnauthorized)
			return
		}
		// An agent never acts as a deployment admin, whatever the account is.
		claims.Role = "user"

		// Enforce the same approval gate the REST API applies via
		// middleware.ApprovedRequired, and honor session revocation. The MCP
		// endpoint is registered outside the approved-only route groups, so
		// without this a pending user could mint a token (GET /api/auth/token)
		// and drive every tool. Re-read from the DB so a just-approved user
		// isn't blocked by a stale long-lived token, a revoked approval takes
		// effect immediately, and a bumped token_version invalidates the token.
		status, tokenVersion, err := db.GetStatusAndTokenVersion(claims.Email)
		if err != nil {
			// Fail closed for these long-lived tokens: without a confirmed
			// current status/version we don't grant access.
			mcpauth.WWWAuthenticate(w, r, true)
			http.Error(w, `{"error":"invalid or expired token"}`, http.StatusUnauthorized)
			return
		}
		if tokenVersion != claims.TokenVersion {
			mcpauth.WWWAuthenticate(w, r, true)
			http.Error(w, `{"error":"token has been revoked","hint":"`+expiredHint+`"}`, http.StatusUnauthorized)
			return
		}
		// A token issued to an app the person approved in the browser ends
		// when they disconnect that app, not an hour later.
		if grantID, ok := mcpauth.GrantOfToken(claims.ID); ok {
			active, err := db.MCPOAuthGrantActive(grantID, claims.Email)
			if err != nil || !active {
				mcpauth.WWWAuthenticate(w, r, true)
				http.Error(w, `{"error":"this app was disconnected; sign in again"}`, http.StatusUnauthorized)
				return
			}
		}
		if status != db.UserStatusApproved {
			http.Error(w, `{"error":"account pending approval"}`, http.StatusForbidden)
			return
		}
		// Agents get nothing until the account has accepted the current Terms
		// of Use and Privacy Policy in the app, where the deployment asks for
		// that (fails closed).
		if ext.Consent != nil {
			if outstanding, err := ext.Consent.Outstanding(claims.Email); err != nil || outstanding {
				http.Error(w, `{"error":"accept the current Terms of Use and Privacy Policy in the app to continue","code":"consent_required"}`, http.StatusForbidden)
				return
			}
		}

		ctx := context.WithValue(r.Context(), userClaimsCtxKey, claims)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// expiredHint tells whoever reads a 401 (an agent relays it to the person)
// what to do about it.
const expiredHint = "Reconnect the amberglow MCP server in your agent to sign in again, or generate a new token on the app's MCP server page."

// userFromContext extracts the authenticated user claims from the request context.
func userFromContext(ctx context.Context) *middleware.UserClaims {
	v := ctx.Value(userClaimsCtxKey)
	if v == nil {
		return nil
	}
	claims, ok := v.(*middleware.UserClaims)
	if !ok {
		return nil
	}
	return claims
}
