package mcpauth

import (
	"net"
	"net/http"
	"net/url"
	"strings"
	"unicode"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
)

const (
	maxRedirectURIs   = 10
	maxRedirectURILen = 2000
	maxClientNameLen  = 100
)

// blockedSchemes can never be a redirect target: the consent page sends the
// browser there with location.assign, and these would run in or read from
// this site.
var blockedSchemes = map[string]bool{
	"javascript": true, "data": true, "vbscript": true, "file": true,
	"about": true, "blob": true, "filesystem": true, "view-source": true,
	"ws": true, "wss": true, "ftp": true,
}

// validRedirectURI accepts what RFC 8252 lets a native app use and what web
// clients use: https anywhere, http only to a loopback address, or an app's
// own private-use scheme (cursor://, vscode://). No fragment, no user info.
func validRedirectURI(raw string) bool {
	if raw == "" || len(raw) > maxRedirectURILen {
		return false
	}
	for _, r := range raw {
		if r < 0x21 || r == 0x7f {
			return false
		}
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Fragment != "" || u.User != nil {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	if blockedSchemes[scheme] {
		return false
	}
	switch scheme {
	case "https":
		return u.Host != ""
	case "http":
		return isLoopback(u.Hostname())
	}
	// A private-use scheme: the operating system hands the URL to the app
	// that registered it.
	return true
}

func isLoopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// matchRedirectURI picks the registered redirect URI the request names. A
// loopback http URI matches with any port (RFC 8252 section 7.3: a native
// app listens on whichever port is free when it signs in).
func matchRedirectURI(registered []string, requested string) (string, bool) {
	if requested == "" {
		if len(registered) == 1 {
			return registered[0], true
		}
		return "", false
	}
	for _, r := range registered {
		if r == requested {
			return requested, true
		}
	}
	req, err := url.Parse(requested)
	if err != nil || !strings.EqualFold(req.Scheme, "http") || !isLoopback(req.Hostname()) {
		return "", false
	}
	for _, r := range registered {
		reg, err := url.Parse(r)
		if err != nil || !strings.EqualFold(reg.Scheme, "http") || !isLoopback(reg.Hostname()) {
			continue
		}
		if strings.EqualFold(reg.Hostname(), req.Hostname()) && reg.Path == req.Path && reg.RawQuery == req.RawQuery {
			return requested, true
		}
	}
	return "", false
}

// cleanClientName makes a client-chosen name safe to show: printable, one
// line, bounded. It is still the client's own claim, and the consent page
// says so.
func cleanClientName(name string) string {
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, name)
	name = strings.Join(strings.Fields(name), " ")
	if r := []rune(name); len(r) > maxClientNameLen {
		name = string(r[:maxClientNameLen])
	}
	return name
}

type registrationRequest struct {
	RedirectURIs            []string `json:"redirect_uris"`
	ClientName              string   `json:"client_name"`
	TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
	GrantTypes              []string `json:"grant_types"`
	ResponseTypes           []string `json:"response_types"`
}

func registrationError(c *gin.Context, code, desc string) {
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusBadRequest, gin.H{"error": code, "error_description": desc})
}

// registerHandler is dynamic client registration (RFC 7591). Every client is
// public: whatever authentication method it asks for, it gets "none" and no
// secret, and proves itself with PKCE instead.
func registerHandler(c *gin.Context) {
	var req registrationRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		registrationError(c, "invalid_client_metadata", "the body must be a JSON client metadata document")
		return
	}
	if len(req.RedirectURIs) == 0 || len(req.RedirectURIs) > maxRedirectURIs {
		registrationError(c, "invalid_redirect_uri", "between 1 and 10 redirect_uris are required")
		return
	}
	for _, u := range req.RedirectURIs {
		if !validRedirectURI(u) {
			registrationError(c, "invalid_redirect_uri", "redirect URIs must be https, http to a loopback address, or an app's own scheme")
			return
		}
	}
	for _, g := range req.GrantTypes {
		if g != "authorization_code" && g != "refresh_token" {
			registrationError(c, "invalid_client_metadata", "only the authorization_code and refresh_token grants are supported")
			return
		}
	}
	for _, t := range req.ResponseTypes {
		if t != "code" {
			registrationError(c, "invalid_client_metadata", "only the code response type is supported")
			return
		}
	}
	name := cleanClientName(req.ClientName)
	if name == "" {
		name = "An MCP client"
	}

	db.CleanupMCPOAuth(GrantMaxAge, GrantIdleTimeout, unusedClientAge)
	client := db.MCPOAuthClient{ClientID: uuid.NewString(), ClientName: name, RedirectURIs: req.RedirectURIs}
	if err := db.InsertMCPOAuthClient(client); err != nil {
		logging.Ctx(c.Request.Context()).Errorf("mcpauth: register client: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "server_error"})
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusCreated, gin.H{
		"client_id":                  client.ClientID,
		"client_id_issued_at":        timeNowUnix(),
		"client_name":                name,
		"redirect_uris":              client.RedirectURIs,
		"grant_types":                []string{"authorization_code", "refresh_token"},
		"response_types":             []string{"code"},
		"token_endpoint_auth_method": "none",
		"scope":                      Scope,
	})
}
