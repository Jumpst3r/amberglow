package mcpserver

import (
	"context"
	"net/http"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/ext"
	"github.com/Jumpst3r/amberglow/backend/middleware"
)

type contextKey string

const userClaimsCtxKey contextKey = "mcp_user"

// Handler returns an http.Handler that serves the MCP Streamable HTTP endpoint
// with JWT bearer token authentication.
func Handler() http.Handler {
	server := mcp.NewServer(
		&mcp.Implementation{Name: "amberglow", Version: "1.0.0"},
		nil,
	)

	registerTools(server)
	// Charged before any tool runs, so an agent loop cannot spend the
	// account's parser and model budget without limit (TR-011).
	server.AddReceivingMiddleware(rateLimitMiddleware)

	mcpHandler := mcp.NewStreamableHTTPHandler(
		func(r *http.Request) *mcp.Server { return server },
		nil,
	)

	return jwtAuthMiddleware(mcpHandler)
}

// jwtAuthMiddleware wraps an http.Handler and validates the Authorization: Bearer <jwt> header.
// On success it stores *middleware.UserClaims in the request context.
func jwtAuthMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authHeader := r.Header.Get("Authorization")
		if !strings.HasPrefix(authHeader, "Bearer ") {
			http.Error(w, `{"error":"missing or invalid Authorization header"}`, http.StatusUnauthorized)
			return
		}
		tokenStr := strings.TrimPrefix(authHeader, "Bearer ")

		// MCP audience only. A browser session cookie's JWT is not accepted
		// here, and an MCP token is not accepted as a session (middleware.Auth).
		claims, err := middleware.ParseJWT(tokenStr, middleware.MCPAudience)
		if err != nil {
			http.Error(w, `{"error":"invalid or expired token"}`, http.StatusUnauthorized)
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
			http.Error(w, `{"error":"invalid or expired token"}`, http.StatusUnauthorized)
			return
		}
		if tokenVersion != claims.TokenVersion {
			http.Error(w, `{"error":"token has been revoked"}`, http.StatusUnauthorized)
			return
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
