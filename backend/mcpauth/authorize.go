package mcpauth

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/auth"
	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/ext"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/logsafe"
	"github.com/Jumpst3r/amberglow/backend/middleware"
	"github.com/Jumpst3r/amberglow/backend/secevent"
)

// consentPath is the app's page where the person decides.
const consentPath = "/oauth/consent"

const maxStateLen = 1024

// toConsentPage sends the browser to the consent page with query q.
func toConsentPage(c *gin.Context, q url.Values) {
	c.Header("Cache-Control", "no-store")
	c.Redirect(http.StatusFound, auth.FrontendURL()+consentPath+"?"+q.Encode())
}

// withParams adds params to a redirect URI's own query.
func withParams(redirectURI string, params url.Values) string {
	u, err := url.Parse(redirectURI)
	if err != nil {
		return redirectURI
	}
	q := u.Query()
	for k, vs := range params {
		for _, v := range vs {
			q.Set(k, v)
		}
	}
	u.RawQuery = q.Encode()
	return u.String()
}

// errorParams are the parameters of an error sent back to the agent.
func errorParams(code, desc, state string) url.Values {
	q := url.Values{"error": {code}}
	if desc != "" {
		q.Set("error_description", desc)
	}
	if state != "" {
		q.Set("state", state)
	}
	return q
}

// validResource accepts a resource indicator (RFC 8707) for a grant of scope:
// this server's MCP endpoint for the MCP tools, its API for the extension.
// The host is not compared: the same server answers on its public host and,
// behind a deployment's edge, on others, and every token of a scope is for
// the same endpoint.
func validResource(scope, raw string) bool {
	if raw == "" {
		return true
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return false
	}
	want := "/mcp"
	if scope == ExtensionScope {
		want = "/api"
	}
	return strings.TrimSuffix(u.Path, "/") == want
}

// validChallenge accepts an S256 code challenge: 43 base64url characters.
func validChallenge(s string) bool {
	if len(s) != 43 {
		return false
	}
	for _, r := range s {
		if !(r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

// authorizeHandler is the authorization endpoint the agent opens in the
// person's browser. A request this server cannot trust to send an error back
// to (unknown client, unregistered redirect URI) ends on the consent page
// with an explanation; any other problem goes back to the agent. A sound one
// is stored and the browser continues to the consent page.
func authorizeHandler(c *gin.Context) {
	q := c.Request.URL.Query()
	if err := ensureFirstParty(q.Get("client_id")); err != nil {
		logging.Ctx(c.Request.Context()).Errorf("mcpauth: authorize: first-party client: %v", err)
		toConsentPage(c, url.Values{"error": {"server_error"}})
		return
	}
	client, err := db.GetMCPOAuthClient(q.Get("client_id"))
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("mcpauth: authorize: client lookup: %v", err)
		toConsentPage(c, url.Values{"error": {"server_error"}})
		return
	}
	if client == nil {
		toConsentPage(c, url.Values{"error": {"unknown_client"}})
		return
	}
	redirectURI, ok := matchRedirectURI(client.RedirectURIs, q.Get("redirect_uri"))
	if !ok {
		toConsentPage(c, url.Values{"error": {"invalid_redirect_uri"}})
		return
	}
	state := q.Get("state")
	if len(state) > maxStateLen {
		toConsentPage(c, url.Values{"error": {"invalid_request"}})
		return
	}
	fail := func(code, desc string) {
		c.Header("Cache-Control", "no-store")
		c.Redirect(http.StatusFound, withParams(redirectURI, errorParams(code, desc, state)))
	}
	if q.Get("response_type") != "code" {
		fail("unsupported_response_type", "only the code response type is supported")
		return
	}
	if q.Get("code_challenge_method") != "S256" || !validChallenge(q.Get("code_challenge")) {
		fail("invalid_request", "PKCE with code_challenge_method S256 is required")
		return
	}
	// The client decides the scope, whatever the request asks for: an agent
	// gets the MCP tools, the extension its own job.
	scope := scopeOf(client.ClientID)
	if !validResource(scope, q.Get("resource")) {
		fail("invalid_target", "this client may be authorized for "+resourcePath(scope)+" only")
		return
	}

	db.CleanupMCPOAuth(GrantMaxAge, GrantIdleTimeout, unusedClientAge)
	id, err := randomToken(24)
	if err != nil {
		fail("server_error", "")
		return
	}
	if err := db.InsertMCPOAuthRequest(db.MCPOAuthRequest{
		ID:            id,
		ClientID:      client.ClientID,
		RedirectURI:   redirectURI,
		CodeChallenge: q.Get("code_challenge"),
		State:         state,
		Scope:         scope,
		ExpiresAt:     timeNow().Add(requestTTL),
	}); err != nil {
		logging.Ctx(c.Request.Context()).Errorf("mcpauth: authorize: store request: %v", err)
		fail("server_error", "")
		return
	}
	toConsentPage(c, url.Values{"request": {id}})
}

// describeRedirect says where the browser goes after the decision, for the
// consent page: the host of a web client, "this computer" for a loopback
// one, or the app scheme that will receive it. Only the server's own
// extension client is described as "the extension in this browser": a client
// that registered itself with an extension's redirect URL is shown by that
// URL's host, so it cannot borrow the wording of the real extension's sign-in.
func describeRedirect(clientID, raw string) gin.H {
	if IsFirstParty(clientID) && isExtensionRedirect(raw) {
		return gin.H{"kind": "extension", "target": ""}
	}
	u, err := url.Parse(raw)
	if err != nil {
		return gin.H{"kind": "app", "target": ""}
	}
	scheme := strings.ToLower(u.Scheme)
	switch {
	case scheme == "http" && isLoopback(u.Hostname()):
		return gin.H{"kind": "loopback", "target": u.Host}
	case scheme == "https":
		return gin.H{"kind": "web", "target": u.Hostname()}
	}
	return gin.H{"kind": "app", "target": scheme}
}

// requestHandler gives the consent page what it shows about a request.
func requestHandler(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	if auth.SessionUser(c) == nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "sign in to continue", "code": "not_signed_in"})
		return
	}
	r, err := db.GetPendingMCPOAuthRequest(c.Param("id"))
	if err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "could not load the request"})
		return
	}
	if r == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "this request has expired or was already answered", "code": "expired"})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"client_name": r.ClientName,
		// first_party: the server named this client, so the name is not the
		// client's own claim.
		"first_party": IsFirstParty(r.ClientID),
		"scope":       r.Scope,
		"redirect":    describeRedirect(r.ClientID, r.RedirectURI),
		"expires_at":  r.ExpiresAt,
	})
}

// approveHandler records the person's approval and hands back where to send
// the browser: the agent's redirect URI with the code. It applies the same
// gates as minting a token by hand (auth tokenHandler): a current session of
// an approved account that has accepted the deployment's terms.
func approveHandler(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	user := auth.SessionUser(c)
	if user == nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "sign in to continue", "code": "not_signed_in"})
		return
	}
	status, tokenVersion, err := db.GetStatusAndTokenVersion(user.Email)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("mcpauth: approve for %q: status lookup failed: %v", logsafe.User(user.Email), err)
		c.JSON(http.StatusUnauthorized, gin.H{"error": "not authenticated"})
		return
	}
	if !middleware.SameGeneration(c, user, tokenVersion) {
		auth.ClearSession(c)
		c.JSON(http.StatusUnauthorized, gin.H{"error": "session has been revoked", "code": "session_revoked"})
		return
	}
	if status != db.UserStatusApproved {
		c.JSON(http.StatusForbidden, gin.H{"error": "your account is waiting for approval", "code": "pending_approval"})
		return
	}
	if ext.Consent != nil {
		if outstanding, err := ext.Consent.Outstanding(user.Email); err != nil || outstanding {
			c.JSON(http.StatusForbidden, gin.H{"error": "accept the current Terms of Use and Privacy Policy first", "code": "consent_required"})
			return
		}
	}

	code, err := randomToken(32)
	if err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "could not approve the request"})
		return
	}
	r, err := db.ApproveMCPOAuthRequest(c.Param("id"), user.Email, tokenVersion, hashToken(code), codeTTL)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("mcpauth: approve: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "could not approve the request"})
		return
	}
	if r == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "this request has expired or was already answered", "code": "expired"})
		return
	}
	secevent.Record(c, secevent.Event{Type: secevent.MCPAppAuthorized, Subject: user.Email, Target: r.ClientID, Detail: map[string]any{"scope": r.Scope}})
	params := url.Values{"code": {code}}
	if r.State != "" {
		params.Set("state", r.State)
	}
	c.JSON(http.StatusOK, gin.H{"redirect_to": withParams(r.RedirectURI, params)})
}

// denyHandler drops the request and hands back the agent's redirect URI with
// access_denied, so the agent stops waiting.
func denyHandler(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	if auth.SessionUser(c) == nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "sign in to continue", "code": "not_signed_in"})
		return
	}
	r, err := db.DeleteMCPOAuthRequest(c.Param("id"))
	if err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "could not decline the request"})
		return
	}
	if r == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "this request has expired or was already answered", "code": "expired"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"redirect_to": withParams(r.RedirectURI, errorParams("access_denied", "the person declined", r.State))})
}

// resourcePath names the endpoint a scope's tokens are for, for errors.
func resourcePath(scope string) string {
	if scope == ExtensionScope {
		return "/api"
	}
	return "/mcp"
}

// isExtensionRedirect reports whether a redirect URI is one a browser's
// identity API hands to an extension (see extensionRedirectURI).
func isExtensionRedirect(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return strings.HasSuffix(host, ".chromiumapp.org") || strings.HasSuffix(host, ".extensions.allizom.org")
}
