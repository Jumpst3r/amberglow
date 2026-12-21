package mcpauth_test

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/mcpauth"
	"github.com/Jumpst3r/amberglow/backend/mcpserver"
	"github.com/Jumpst3r/amberglow/backend/middleware"
)

// flow drives the authorization server and /mcp the way an agent and the
// person's browser do.
type flow struct {
	t      *testing.T
	r      *gin.Engine
	cookie string
	// remote, when set, is the client address requests come from: the
	// endpoints' rate limits are per address and shared by the package's
	// tests.
	remote string
}

func newFlow(t *testing.T, userID string) *flow {
	t.Helper()
	dsn := os.Getenv("TEST_POSTGRES_URL")
	if dsn == "" {
		t.Skip("TEST_POSTGRES_URL not set; skipping database integration test")
	}
	if db.DB == nil {
		if err := db.Connect(dsn); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("JWT_SECRET", strings.Repeat("s", 40))
	t.Setenv("FRONTEND_URL", "/")
	cleanup := func() {
		_, _ = db.DB.Exec(`DELETE FROM mcp_oauth_grants WHERE user_id = $1`, userID)
		_, _ = db.DB.Exec(`DELETE FROM users WHERE user_id = $1`, userID)
	}
	cleanup()
	t.Cleanup(cleanup)
	if _, _, err := db.UpsertUser(userID, "Tester", true); err != nil {
		t.Fatal(err)
	}
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(middleware.Auth(), middleware.ExtensionScopeGuard())
	r.Any("/mcp", mcpauth.Challenge(), gin.WrapH(mcpserver.Handler()))
	// Stand-ins for an extension route and one the extension may not use.
	whoami := func(c *gin.Context) {
		if u := middleware.GetUser(c); u != nil {
			c.JSON(http.StatusOK, gin.H{"user": u.Email})
			return
		}
		c.JSON(http.StatusUnauthorized, gin.H{"error": "not authenticated"})
	}
	r.GET("/api/user/collections", whoami)
	r.GET("/api/user/documents", whoami)
	mcpauth.RegisterWellKnown(r)
	mcpauth.RegisterRoutes(r.Group("/api"))
	f := &flow{t: t, r: r}
	f.signIn(userID)
	return f
}

// signIn gives the browser a session of the account's current generation.
func (f *flow) signIn(userID string) {
	f.t.Helper()
	tv, err := db.GetTokenVersion(userID)
	if err != nil {
		f.t.Fatal(err)
	}
	f.cookie, err = middleware.MintJWT(middleware.SessionAudience, "Tester", userID, "", "user", db.UserStatusApproved, tv, time.Hour)
	if err != nil {
		f.t.Fatal(err)
	}
}

func (f *flow) do(method, target, contentType, body string, withCookie bool, header ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.Host = "papers.example"
	if f.remote != "" {
		req.RemoteAddr = f.remote
	}
	req.Header.Set("X-Forwarded-Proto", "https")
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if withCookie {
		req.AddCookie(&http.Cookie{Name: "auth_token", Value: f.cookie})
	}
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	w := httptest.NewRecorder()
	f.r.ServeHTTP(w, req)
	return w
}

func (f *flow) form(target string, v url.Values) (int, map[string]any) {
	w := f.do(http.MethodPost, target, "application/x-www-form-urlencoded", v.Encode(), false)
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func (f *flow) register(redirect string) string {
	f.t.Helper()
	w := f.do(http.MethodPost, "/api/oauth/register", "application/json",
		`{"client_name":"Test agent","redirect_uris":["`+redirect+`"],"token_endpoint_auth_method":"none"}`, false)
	if w.Code != http.StatusCreated {
		f.t.Fatalf("register: %d %s", w.Code, w.Body)
	}
	var out struct {
		ClientID string `json:"client_id"`
		Method   string `json:"token_endpoint_auth_method"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	if out.ClientID == "" || out.Method != "none" {
		f.t.Fatalf("register answer: %s", w.Body)
	}
	return out.ClientID
}

func challengeOf(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// authorize runs the browser's part: the authorization endpoint, the consent
// page's approval. It returns the code.
func (f *flow) authorize(clientID, redirect, verifier string) string {
	f.t.Helper()
	q := url.Values{
		"response_type": {"code"}, "client_id": {clientID}, "redirect_uri": {redirect},
		"code_challenge": {challengeOf(verifier)}, "code_challenge_method": {"S256"},
		"state": {"st4te"}, "resource": {"https://papers.example/mcp"}, "scope": {"mcp"},
	}
	w := f.do(http.MethodGet, "/api/oauth/authorize?"+q.Encode(), "", "", false)
	loc, _ := url.Parse(w.Header().Get("Location"))
	if w.Code != http.StatusFound || loc.Path != "/oauth/consent" || loc.Query().Get("request") == "" {
		f.t.Fatalf("authorize: %d %q", w.Code, w.Header().Get("Location"))
	}
	id := loc.Query().Get("request")

	if w := f.do(http.MethodGet, "/api/oauth/requests/"+id, "", "", false); w.Code != http.StatusUnauthorized {
		f.t.Errorf("request without a session: %d", w.Code)
	}
	w = f.do(http.MethodGet, "/api/oauth/requests/"+id, "", "", true)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"client_name":"Test agent"`) || !strings.Contains(w.Body.String(), `"kind":"loopback"`) {
		f.t.Fatalf("request: %d %s", w.Code, w.Body)
	}
	w = f.do(http.MethodPost, "/api/oauth/requests/"+id+"/approve", "", "", true)
	if w.Code != http.StatusOK {
		f.t.Fatalf("approve: %d %s", w.Code, w.Body)
	}
	var out struct {
		RedirectTo string `json:"redirect_to"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	back, _ := url.Parse(out.RedirectTo)
	if !strings.HasPrefix(out.RedirectTo, redirect+"?") || back.Query().Get("state") != "st4te" || back.Query().Get("code") == "" {
		f.t.Fatalf("redirect back: %q", out.RedirectTo)
	}
	// Approved once only.
	if w := f.do(http.MethodPost, "/api/oauth/requests/"+id+"/approve", "", "", true); w.Code != http.StatusNotFound {
		f.t.Errorf("second approval: %d", w.Code)
	}
	return back.Query().Get("code")
}

func (f *flow) exchange(clientID, redirect, code, verifier string) (int, map[string]any) {
	return f.form("/api/oauth/token", url.Values{
		"grant_type": {"authorization_code"}, "code": {code}, "code_verifier": {verifier},
		"client_id": {clientID}, "redirect_uri": {redirect}, "resource": {"https://papers.example/mcp"},
	})
}

func (f *flow) refresh(clientID, token string) (int, map[string]any) {
	return f.form("/api/oauth/token", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {token}, "client_id": {clientID}})
}

// mcpStatus is what /mcp answers an initialize with this bearer token.
func (f *flow) mcpStatus(token string) *httptest.ResponseRecorder {
	h := []string{"Accept", "application/json, text/event-stream"}
	if token != "" {
		h = append(h, "Authorization", "Bearer "+token)
	}
	return f.do(http.MethodPost, "/mcp", "application/json",
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`,
		false, h...)
}

func TestMCPOAuthFlow(t *testing.T) {
	const user = "mcp-oauth-flow@example.test"
	f := newFlow(t, user)

	// Discovery: a 401 from /mcp leads to the resource metadata, which leads
	// to the authorization server's.
	w := f.mcpStatus("")
	if w.Code != http.StatusUnauthorized || !strings.Contains(w.Header().Get("WWW-Authenticate"), `resource_metadata="https://papers.example/.well-known/oauth-protected-resource/mcp"`) {
		t.Fatalf("unauthenticated /mcp: %d %q", w.Code, w.Header().Get("WWW-Authenticate"))
	}
	w = f.do(http.MethodGet, "/.well-known/oauth-protected-resource/mcp", "", "", false)
	if !strings.Contains(w.Body.String(), `"resource":"https://papers.example/mcp"`) || !strings.Contains(w.Body.String(), `"authorization_servers":["https://papers.example"]`) {
		t.Fatalf("resource metadata: %s", w.Body)
	}
	w = f.do(http.MethodGet, "/.well-known/oauth-authorization-server", "", "", false)
	for _, want := range []string{`"issuer":"https://papers.example"`, `"token_endpoint":"https://papers.example/api/oauth/token"`, `"code_challenge_methods_supported":["S256"]`} {
		if !strings.Contains(w.Body.String(), want) {
			t.Errorf("authorization server metadata lacks %s: %s", want, w.Body)
		}
	}

	const registered = "http://127.0.0.1:5555/callback"
	const redirect = "http://127.0.0.1:61001/callback" // another port: allowed for loopback
	clientID := f.register(registered)
	verifier := strings.Repeat("v", 50)

	// A wrong verifier spends the code.
	code := f.authorize(clientID, redirect, verifier)
	if status, out := f.exchange(clientID, redirect, code, strings.Repeat("x", 50)); status != http.StatusBadRequest || out["error"] != "invalid_grant" {
		t.Errorf("wrong verifier: %d %v", status, out)
	}
	if status, _ := f.exchange(clientID, redirect, code, verifier); status != http.StatusBadRequest {
		t.Errorf("a spent code was accepted: %d", status)
	}

	code = f.authorize(clientID, redirect, verifier)
	status, tokens := f.exchange(clientID, redirect, code, verifier)
	if status != http.StatusOK || tokens["token_type"] != "Bearer" || tokens["refresh_token"] == nil {
		t.Fatalf("exchange: %d %v", status, tokens)
	}
	access, refresh1 := tokens["access_token"].(string), tokens["refresh_token"].(string)
	if w := f.mcpStatus(access); w.Code != http.StatusOK {
		t.Fatalf("/mcp with the access token: %d %s", w.Code, w.Body)
	}

	// Refreshing rotates the refresh token. Within the grace period the
	// replaced one still works (two processes sharing a login).
	status, tokens = f.refresh(clientID, refresh1)
	if status != http.StatusOK || tokens["refresh_token"] == refresh1 {
		t.Fatalf("refresh: %d %v", status, tokens)
	}
	refresh2 := tokens["refresh_token"].(string)
	if status, _ := f.refresh(clientID, refresh1); status != http.StatusOK {
		t.Errorf("replaced token within the grace period: %d", status)
	}
	if status, _ := f.refresh("another-client", refresh2); status != http.StatusBadRequest {
		t.Errorf("another client's refresh token: %d", status)
	}
	// After it, presenting a replaced token ends the grant, and with it every
	// token of that grant.
	if _, err := db.DB.Exec(`UPDATE mcp_oauth_refresh_tokens SET replaced_at = now() - interval '10 minutes' WHERE replaced_at IS NOT NULL`); err != nil {
		t.Fatal(err)
	}
	if status, out := f.refresh(clientID, refresh1); status != http.StatusBadRequest || out["error"] != "invalid_grant" {
		t.Errorf("reused refresh token: %d %v", status, out)
	}
	if status, _ := f.refresh(clientID, refresh2); status != http.StatusBadRequest {
		t.Errorf("the grant survived a reuse: %d", status)
	}
	if w := f.mcpStatus(access); w.Code != http.StatusUnauthorized || !strings.Contains(w.Header().Get("WWW-Authenticate"), `error="invalid_token"`) {
		t.Errorf("access token of an ended grant: %d %q", w.Code, w.Header().Get("WWW-Authenticate"))
	}

	// Connected apps: listed, and disconnecting one stops its access token
	// at once.
	code = f.authorize(clientID, redirect, verifier)
	_, tokens = f.exchange(clientID, redirect, code, verifier)
	access = tokens["access_token"].(string)
	w = f.do(http.MethodGet, "/api/oauth/apps", "", "", true)
	var apps struct {
		Apps []struct {
			ID         string `json:"id"`
			ClientName string `json:"client_name"`
		} `json:"apps"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &apps)
	if len(apps.Apps) != 1 || apps.Apps[0].ClientName != "Test agent" {
		t.Fatalf("apps: %s", w.Body)
	}
	if w := f.do(http.MethodDelete, "/api/oauth/apps/"+apps.Apps[0].ID, "", "", false); w.Code != http.StatusUnauthorized {
		t.Errorf("disconnect without a session: %d", w.Code)
	}
	if w := f.do(http.MethodDelete, "/api/oauth/apps/"+apps.Apps[0].ID, "", "", true); w.Code != http.StatusOK {
		t.Fatalf("disconnect: %d %s", w.Code, w.Body)
	}
	if w := f.mcpStatus(access); w.Code != http.StatusUnauthorized {
		t.Errorf("access token of a disconnected app: %d", w.Code)
	}

	// Signing out everywhere ends a grant too.
	code = f.authorize(clientID, redirect, verifier)
	_, tokens = f.exchange(clientID, redirect, code, verifier)
	if err := db.BumpTokenVersion(user); err != nil {
		t.Fatal(err)
	}
	if status, _ := f.refresh(clientID, tokens["refresh_token"].(string)); status != http.StatusBadRequest {
		t.Errorf("refresh after signing out everywhere: %d", status)
	}

	// So does it end a code approved before it and not yet exchanged.
	f.signIn(user)
	code = f.authorize(clientID, redirect, verifier)
	if err := db.BumpTokenVersion(user); err != nil {
		t.Fatal(err)
	}
	if status, out := f.exchange(clientID, redirect, code, verifier); status != http.StatusBadRequest || out["error"] != "invalid_grant" {
		t.Errorf("code approved before signing out everywhere: %d %v", status, out)
	}
}

func TestMCPOAuthRefusals(t *testing.T) {
	const user = "mcp-oauth-refusals@example.test"
	f := newFlow(t, user)
	const redirect = "https://agent.example/cb"
	clientID := f.register(redirect)
	base := url.Values{
		"response_type": {"code"}, "client_id": {clientID}, "redirect_uri": {redirect},
		"code_challenge": {challengeOf(strings.Repeat("v", 50))}, "code_challenge_method": {"S256"}, "state": {"s"},
	}
	authorize := func(change func(url.Values)) *url.URL {
		q := url.Values{}
		for k, v := range base {
			q[k] = append([]string(nil), v...)
		}
		change(q)
		w := f.do(http.MethodGet, "/api/oauth/authorize?"+q.Encode(), "", "", false)
		u, _ := url.Parse(w.Header().Get("Location"))
		return u
	}
	// Not trusted to receive an error: shown on the consent page.
	if u := authorize(func(q url.Values) { q.Set("client_id", "nope") }); u.Path != "/oauth/consent" || u.Query().Get("error") != "unknown_client" {
		t.Errorf("unknown client: %v", u)
	}
	if u := authorize(func(q url.Values) { q.Set("redirect_uri", "https://evil.example/cb") }); u.Path != "/oauth/consent" || u.Query().Get("error") != "invalid_redirect_uri" {
		t.Errorf("unregistered redirect: %v", u)
	}
	// Anything else goes back to the client.
	if u := authorize(func(q url.Values) { q.Del("code_challenge") }); u.Host != "agent.example" || u.Query().Get("error") != "invalid_request" || u.Query().Get("state") != "s" {
		t.Errorf("no PKCE: %v", u)
	}
	if u := authorize(func(q url.Values) { q.Set("code_challenge_method", "plain") }); u.Query().Get("error") != "invalid_request" {
		t.Errorf("plain PKCE: %v", u)
	}
	if u := authorize(func(q url.Values) { q.Set("resource", "https://elsewhere.example/api") }); u.Query().Get("error") != "invalid_target" {
		t.Errorf("another resource: %v", u)
	}

	// Declining sends access_denied back.
	u := authorize(func(url.Values) {})
	w := f.do(http.MethodPost, "/api/oauth/requests/"+u.Query().Get("request")+"/deny", "", "", true)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "error=access_denied") {
		t.Errorf("deny: %d %s", w.Code, w.Body)
	}

	// A pending account cannot approve.
	if _, err := db.DB.Exec(`UPDATE users SET status = 'pending' WHERE user_id = $1`, user); err != nil {
		t.Fatal(err)
	}
	u = authorize(func(url.Values) {})
	if w := f.do(http.MethodPost, "/api/oauth/requests/"+u.Query().Get("request")+"/approve", "", "", true); w.Code != http.StatusForbidden {
		t.Errorf("pending account approving: %d %s", w.Code, w.Body)
	}

	// Registration refuses what the consent page could not send a browser to
	// safely.
	for _, bad := range []string{`{"redirect_uris":["javascript:alert(1)"]}`, `{"redirect_uris":["http://example.com/cb"]}`, `{"redirect_uris":[]}`, `{}`} {
		if w := f.do(http.MethodPost, "/api/oauth/register", "application/json", bad, false); w.Code != http.StatusBadRequest {
			t.Errorf("register %s: %d", bad, w.Code)
		}
	}
	if status, out := f.form("/api/oauth/token", url.Values{"grant_type": {"password"}}); status != http.StatusBadRequest || out["error"] != "unsupported_grant_type" {
		t.Errorf("password grant: %d %v", status, out)
	}
}
