// Package mcpauth is the OAuth 2.1 authorization server MCP clients use to
// connect to /mcp, as the MCP authorization specification describes it, and
// that the browser extension signs in through (clients.go):
//
//   - /mcp answers an unauthenticated request with 401 and a WWW-Authenticate
//     header naming its protected resource metadata (RFC 9728), which names
//     this server as its authorization server (RFC 8414 metadata).
//   - The agent registers itself (dynamic client registration, RFC 7591; public
//     clients only) and sends the person's browser to the authorization
//     endpoint with a PKCE challenge.
//   - The person, signed in to the app, sees which agent is asking and allows
//     or declines it on the consent page (frontend /oauth/consent).
//   - The agent exchanges the code for a short-lived access token (a JWT for
//     middleware.MCPAudience, which /mcp already accepts) and a refresh token,
//     and renews the access token by itself from then on.
//
// The browser extension takes the same path as a client the server defines
// itself, with a fixed client_id and redirect URIs (no registration). Its
// grant carries the extension scope, and its access token is a JWT for
// middleware.ExtensionOAuthAudience, which middleware.Auth accepts on the
// extension's routes only.
//
// The person never copies a token, and an expired access token is renewed
// without them. Each approval is a "connected app" they can revoke in the
// settings; signing out everywhere ends them all.
package mcpauth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/middleware"
)

const (
	// AccessTokenTTL is how long one access token lasts. The agent renews it
	// with its refresh token, so it can be short.
	AccessTokenTTL = time.Hour
	// GrantMaxAge is how long one approval lasts, however often it is
	// renewed; after it the agent sends the person through the browser again,
	// which is one click while they are signed in. Matches the longest-lived
	// browser-extension key.
	GrantMaxAge = 90 * 24 * time.Hour
	// GrantIdleTimeout ends an approval nobody has used for this long, like
	// db.ExtensionTokenIdleTimeout.
	GrantIdleTimeout = 60 * 24 * time.Hour
	// RefreshReuseGrace is how long a replaced refresh token still works. Two
	// agent processes sharing one stored login (two terminals) can refresh at
	// the same moment; the slower one must not lose the connection for it.
	// After this, presenting a replaced token is treated as theft and ends the
	// grant.
	RefreshReuseGrace = 2 * time.Minute
	// keepReplaced is how long a replaced refresh token is remembered, so that
	// its reuse is recognised.
	keepReplaced = 14 * 24 * time.Hour
	// requestTTL is how long the person has to decide on the consent page.
	requestTTL = 15 * time.Minute
	// codeTTL is how long an approved code may wait to be exchanged.
	codeTTL = 2 * time.Minute
	// unusedClientAge prunes registrations nobody ever approved.
	unusedClientAge = 7 * 24 * time.Hour

	// Scope is what an agent that registered itself is granted: the MCP
	// tools, as the person. The browser extension, a client this server
	// defines (clients.go), is granted ExtensionScope instead.
	Scope = middleware.OAuthScopeMCP
	// ExtensionScope is the browser extension's job: list and create
	// collections, import papers, ask for a collection suggestion
	// (middleware.DefaultExtensionScopes), and nothing else.
	ExtensionScope = middleware.OAuthScopeExtension
)

// randomToken returns n random bytes, base64url without padding.
func randomToken(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// hashToken is the storage form of a code or refresh token (hex sha256).
func hashToken(t string) string {
	sum := sha256.Sum256([]byte(t))
	return hex.EncodeToString(sum[:])
}

// PublicOrigin is the scheme and host the caller addressed this server at,
// for the URLs the discovery documents name. An agent checks that the
// protected resource metadata names the very URL it connected to, so the
// origin follows the request: the deployment's PublicHostResolver, else an
// X-Forwarded-Host a reverse proxy set, else the Host header. When
// FRONTEND_URL is an absolute URL on that same host its scheme wins, since a
// TLS proxy in front of the app's own nginx would otherwise make it "http".
//
// Nothing here is a security decision: every token this server issues is for
// the same resource, and the documents only tell the caller where to go.
func PublicOrigin(c *gin.Context) string {
	host := ""
	if middleware.PublicHostResolver != nil {
		if h, ok := middleware.PublicHostResolver(c); ok {
			host = h
		}
	}
	if host == "" {
		host = firstHeaderValue(c.GetHeader("X-Forwarded-Host"))
	}
	if host == "" {
		host = c.Request.Host
	}
	host = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	if !validHost(host) {
		host = "localhost"
	}

	if fu, err := url.Parse(strings.TrimSpace(os.Getenv("FRONTEND_URL"))); err == nil &&
		(fu.Scheme == "https" || fu.Scheme == "http") && strings.EqualFold(fu.Host, host) {
		return fu.Scheme + "://" + host
	}
	scheme := "http"
	switch strings.ToLower(firstHeaderValue(c.GetHeader("X-Forwarded-Proto"))) {
	case "https":
		scheme = "https"
	case "http":
	default:
		if c.Request.TLS != nil {
			scheme = "https"
		}
	}
	host = strings.TrimSuffix(host, map[string]string{"https": ":443", "http": ":80"}[scheme])
	return scheme + "://" + host
}

func firstHeaderValue(v string) string {
	if i := strings.IndexByte(v, ','); i >= 0 {
		v = v[:i]
	}
	return strings.TrimSpace(v)
}

// validHost accepts a host[:port] made of the characters a DNS name, an IPv4
// or a bracketed IPv6 address uses, so a header value cannot break out of the
// quoted string in WWW-Authenticate or the JSON documents.
func validHost(h string) bool {
	if h == "" || len(h) > 255 {
		return false
	}
	for _, r := range h {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
		case r == '.', r == '-', r == ':', r == '[', r == ']':
		default:
			return false
		}
	}
	return true
}

// GrantTokenID is the token ID an access token of grant id carries.
func GrantTokenID(grantID string) string { return middleware.OAuthGrantTokenID(grantID) }

// GrantOfToken returns the grant an access token was issued under, from its
// token ID; ok is false for a token minted by hand in the app (auth
// tokenHandler), which belongs to no grant.
func GrantOfToken(jti string) (grantID string, ok bool) { return middleware.OAuthGrantOfToken(jti) }

// ResourceURL is the protected resource: the MCP endpoint.
func ResourceURL(origin string) string { return origin + "/mcp" }

// resourceMetadataURL is where the protected resource metadata for /mcp is
// served (RFC 9728 section 3.1: the well-known prefix before the path).
func resourceMetadataURL(origin string) string {
	return origin + "/.well-known/oauth-protected-resource/mcp"
}

type ctxKey struct{}

// Challenge is the gin middleware for /mcp: it works out the URL of the
// protected resource metadata for this request so that the MCP handler,
// which is plain net/http, can name it in a 401's WWW-Authenticate header
// (see WWWAuthenticate).
func Challenge() gin.HandlerFunc {
	return func(c *gin.Context) {
		u := resourceMetadataURL(PublicOrigin(c))
		c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), ctxKey{}, u))
		c.Next()
	}
}

// WWWAuthenticate sets the header a 401 from /mcp carries: the Bearer scheme,
// the resource metadata that leads the agent to sign-in, and with
// invalidToken, that the token it sent is no longer good (expired, revoked),
// which tells it to refresh or sign in again rather than give up.
func WWWAuthenticate(w http.ResponseWriter, r *http.Request, invalidToken bool) {
	parts := []string{}
	if invalidToken {
		parts = append(parts, `error="invalid_token"`)
	}
	if u, ok := r.Context().Value(ctxKey{}).(string); ok && u != "" {
		parts = append(parts, `resource_metadata="`+u+`"`)
	}
	parts = append(parts, `scope="`+Scope+`"`)
	w.Header().Set("WWW-Authenticate", "Bearer "+strings.Join(parts, ", "))
}
