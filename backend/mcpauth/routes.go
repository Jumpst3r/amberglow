package mcpauth

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/middleware"
)

// Paths of the endpoints, below /api so every front end that already passes
// /api to the backend (the app's nginx, the dev server, a deployment's edge)
// reaches them without new routing. Only the two discovery documents must sit
// at the root, under /.well-known.
const (
	authorizePath = "/api/oauth/authorize"
	tokenPath     = "/api/oauth/token"
	registerPath  = "/api/oauth/register"
	revokePath    = "/api/oauth/revoke"
)

// Limits for the endpoints anyone can reach, per client address.
func registerLimit() middleware.Limit {
	return middleware.Limit{Name: "oauth.register", RPS: 1.0 / 6, Burst: 10, Cost: 1}
}
func authorizeLimit() middleware.Limit {
	return middleware.Limit{Name: "oauth.authorize", RPS: 1, Burst: 30, Cost: 1}
}
func tokenLimit() middleware.Limit {
	return middleware.Limit{Name: "oauth.token", RPS: 2, Burst: 60, Cost: 1}
}

// RegisterWellKnown serves the discovery documents at the root of the
// engine. The protected resource metadata answers both at its path-specific
// location (for /mcp) and at the bare one, which some clients try first.
func RegisterWellKnown(r *gin.Engine) {
	r.GET("/.well-known/oauth-protected-resource", protectedResourceHandler)
	r.GET("/.well-known/oauth-protected-resource/mcp", protectedResourceHandler)
	r.GET("/.well-known/oauth-authorization-server", authServerMetadataHandler)
	// RFC 8414 section 3.1 places the metadata of an issuer with a path after
	// the well-known prefix; some clients derive the issuer from the MCP URL
	// when they skip the resource metadata.
	r.GET("/.well-known/oauth-authorization-server/mcp", authServerMetadataHandler)
}

// RegisterRoutes mounts the authorization server under api ("/api").
func RegisterRoutes(api *gin.RouterGroup) {
	api.POST("/oauth/register", middleware.RateLimiter(registerLimit()), registerHandler)
	api.GET("/oauth/authorize", middleware.RateLimiter(authorizeLimit()), authorizeHandler)
	api.POST("/oauth/token", middleware.RateLimiter(tokenLimit()), tokenHandler)
	api.POST("/oauth/revoke", middleware.RateLimiter(tokenLimit()), revokeHandler)

	// The consent page's calls, and the list of connected apps in settings:
	// a browser session only.
	api.GET("/oauth/requests/:id", requestHandler)
	api.POST("/oauth/requests/:id/approve", approveHandler)
	api.POST("/oauth/requests/:id/deny", denyHandler)
	api.GET("/oauth/apps", listAppsHandler)
	api.DELETE("/oauth/apps/:id", revokeAppHandler)
}

// PublicPath reports whether a request path belongs to the part of the
// authorization server agents call from anywhere, browser-based clients
// included: the discovery documents, registration, the token and revocation
// endpoints. None of them reads the session cookie, so any origin may call
// them (the CORS configuration asks).
func PublicPath(path string) bool {
	switch path {
	case "/.well-known/oauth-protected-resource",
		"/.well-known/oauth-protected-resource/mcp",
		"/.well-known/oauth-authorization-server",
		"/.well-known/oauth-authorization-server/mcp",
		registerPath, tokenPath, revokePath:
		return true
	}
	return false
}

func protectedResourceHandler(c *gin.Context) {
	origin := PublicOrigin(c)
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{
		"resource":                 ResourceURL(origin),
		"authorization_servers":    []string{origin},
		"bearer_methods_supported": []string{"header"},
		"scopes_supported":         []string{Scope},
		"resource_name":            "Amberglow",
	})
}

func authServerMetadataHandler(c *gin.Context) {
	origin := PublicOrigin(c)
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{
		"issuer":                                     origin,
		"authorization_endpoint":                     origin + authorizePath,
		"token_endpoint":                             origin + tokenPath,
		"registration_endpoint":                      origin + registerPath,
		"revocation_endpoint":                        origin + revokePath,
		"scopes_supported":                           []string{Scope, ExtensionScope},
		"response_types_supported":                   []string{"code"},
		"response_modes_supported":                   []string{"query"},
		"grant_types_supported":                      []string{"authorization_code", "refresh_token"},
		"token_endpoint_auth_methods_supported":      []string{"none"},
		"revocation_endpoint_auth_methods_supported": []string{"none"},
		"code_challenge_methods_supported":           []string{"S256"},
	})
}
