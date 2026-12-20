package mcpauth_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/mcpauth"
)

// extensionRedirect is what Chrome's identity.getRedirectURL() returns for
// the published extension.
const extensionRedirect = "https://nbjbifokonhnlkhomcgfolpkepiaefjo.chromiumapp.org/"

// authorizeExtension runs the browser's part for the extension's client and
// returns the code.
func (f *flow) authorizeExtension(verifier string) string {
	f.t.Helper()
	q := url.Values{
		"response_type": {"code"}, "client_id": {mcpauth.ExtensionClientID}, "redirect_uri": {extensionRedirect},
		"code_challenge": {challengeOf(verifier)}, "code_challenge_method": {"S256"}, "state": {"ext-state"},
	}
	w := f.do(http.MethodGet, "/api/oauth/authorize?"+q.Encode(), "", "", false)
	loc, _ := url.Parse(w.Header().Get("Location"))
	if w.Code != http.StatusFound || loc.Path != "/oauth/consent" || loc.Query().Get("request") == "" {
		f.t.Fatalf("authorize: %d %q", w.Code, w.Header().Get("Location"))
	}
	id := loc.Query().Get("request")
	w = f.do(http.MethodGet, "/api/oauth/requests/"+id, "", "", true)
	var req struct {
		ClientName string `json:"client_name"`
		FirstParty bool   `json:"first_party"`
		Scope      string `json:"scope"`
		Redirect   struct {
			Kind string `json:"kind"`
		} `json:"redirect"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &req)
	if w.Code != http.StatusOK || !req.FirstParty || req.Scope != "extension" || req.Redirect.Kind != "extension" || req.ClientName != "Amberglow browser extension" {
		f.t.Fatalf("request: %d %s", w.Code, w.Body)
	}
	w = f.do(http.MethodPost, "/api/oauth/requests/"+id+"/approve", "", "", true)
	var out struct {
		RedirectTo string `json:"redirect_to"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	back, _ := url.Parse(out.RedirectTo)
	if w.Code != http.StatusOK || !strings.HasPrefix(out.RedirectTo, extensionRedirect+"?") || back.Query().Get("state") != "ext-state" {
		f.t.Fatalf("approve: %d %s", w.Code, w.Body)
	}
	return back.Query().Get("code")
}

func (f *flow) exchangeExtension(code, verifier, resource string) (int, map[string]any) {
	v := url.Values{
		"grant_type": {"authorization_code"}, "code": {code}, "code_verifier": {verifier},
		"client_id": {mcpauth.ExtensionClientID}, "redirect_uri": {extensionRedirect},
	}
	if resource != "" {
		v.Set("resource", resource)
	}
	return f.form("/api/oauth/token", v)
}

// api calls a library route with a bearer token.
func (f *flow) api(path, token string) int {
	return f.do(http.MethodGet, path, "", "", false, "Authorization", "Bearer "+token).Code
}

func TestExtensionOAuthFlow(t *testing.T) {
	const user = "ext-oauth-flow@example.test"
	f := newFlow(t, user)
	f.remote = "192.0.2.71:1234"
	verifier := strings.Repeat("e", 64)

	code := f.authorizeExtension(verifier)
	status, tokens := f.exchangeExtension(code, verifier, "https://papers.example/api")
	if status != http.StatusOK || tokens["scope"] != "extension" || tokens["refresh_token"] == nil {
		t.Fatalf("exchange: %d %v", status, tokens)
	}
	access, refresh := tokens["access_token"].(string), tokens["refresh_token"].(string)

	// The access token works on the extension's routes, as the person, and
	// nowhere else: not on the rest of the API, not on /mcp.
	w := f.do(http.MethodGet, "/api/user/collections", "", "", false, "Authorization", "Bearer "+access)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), user) {
		t.Fatalf("collections with the extension's token: %d %s", w.Code, w.Body)
	}
	if w := f.do(http.MethodGet, "/api/user/documents", "", "", false, "Authorization", "Bearer "+access); w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "extension_token_not_permitted") {
		t.Errorf("a route outside the extension's job: %d %s", w.Code, w.Body)
	}
	// ExtensionScopeGuard refuses it before /mcp, as it does a pasted key.
	if w := f.mcpStatus(access); w.Code != http.StatusForbidden {
		t.Errorf("/mcp with the extension's token: %d", w.Code)
	}

	// An agent's token is no extension credential.
	clientID := f.register("http://127.0.0.1:5555/callback")
	mcpCode := f.authorize(clientID, "http://127.0.0.1:5555/callback", verifier)
	_, mcpTokens := f.exchange(clientID, "http://127.0.0.1:5555/callback", mcpCode, verifier)
	if got := f.api("/api/user/collections", mcpTokens["access_token"].(string)); got != http.StatusUnauthorized {
		t.Errorf("collections with an MCP token: %d", got)
	}

	// The extension's browsers and the agents are listed apart.
	for scope, want := range map[string]string{"extension": "Amberglow browser extension", "": "Test agent", "mcp": "Test agent"} {
		w := f.do(http.MethodGet, "/api/oauth/apps?scope="+scope, "", "", true)
		if scope == "" {
			w = f.do(http.MethodGet, "/api/oauth/apps", "", "", true)
		}
		var apps struct {
			Apps []struct {
				ClientName string `json:"client_name"`
			} `json:"apps"`
		}
		_ = json.Unmarshal(w.Body.Bytes(), &apps)
		if len(apps.Apps) != 1 || apps.Apps[0].ClientName != want {
			t.Errorf("apps for scope %q: %s", scope, w.Body)
		}
	}

	// Refreshing gives a working token of the same scope.
	status, tokens = f.refresh(mcpauth.ExtensionClientID, refresh)
	if status != http.StatusOK || tokens["scope"] != "extension" {
		t.Fatalf("refresh: %d %v", status, tokens)
	}
	access, refresh = tokens["access_token"].(string), tokens["refresh_token"].(string)
	if got := f.api("/api/user/collections", access); got != http.StatusOK {
		t.Errorf("collections after a refresh: %d", got)
	}

	// Signing out of the extension (RFC 7009) ends the access token at once.
	if status, _ := f.form("/api/oauth/revoke", url.Values{"token": {refresh}, "client_id": {mcpauth.ExtensionClientID}}); status != http.StatusOK {
		t.Fatalf("revoke: %d", status)
	}
	if got := f.api("/api/user/collections", access); got != http.StatusUnauthorized {
		t.Errorf("collections after signing out of the extension: %d", got)
	}

	// So does signing out everywhere.
	code = f.authorizeExtension(verifier)
	_, tokens = f.exchangeExtension(code, verifier, "")
	access = tokens["access_token"].(string)
	if got := f.api("/api/user/collections", access); got != http.StatusOK {
		t.Fatalf("collections: %d", got)
	}
	if err := db.BumpTokenVersion(user); err != nil {
		t.Fatal(err)
	}
	if got := f.api("/api/user/collections", access); got != http.StatusUnauthorized {
		t.Errorf("collections after signing out everywhere: %d", got)
	}
}

func TestExtensionOAuthRefusals(t *testing.T) {
	const user = "ext-oauth-refusals@example.test"
	f := newFlow(t, user)
	f.remote = "192.0.2.72:1234"
	verifier := strings.Repeat("r", 64)
	authorize := func(change func(url.Values)) *url.URL {
		q := url.Values{
			"response_type": {"code"}, "client_id": {mcpauth.ExtensionClientID}, "redirect_uri": {extensionRedirect},
			"code_challenge": {challengeOf(verifier)}, "code_challenge_method": {"S256"}, "state": {"s"},
		}
		change(q)
		w := f.do(http.MethodGet, "/api/oauth/authorize?"+q.Encode(), "", "", false)
		u, _ := url.Parse(w.Header().Get("Location"))
		return u
	}

	// Only the published builds' redirects (and BROWSER_EXTENSION_IDS) may
	// receive the extension's codes: not another extension, not a site.
	for _, other := range []string{"https://abcdefghijklmnopabcdefghijklmnop.chromiumapp.org/", "https://evil.example/cb"} {
		if u := authorize(func(q url.Values) { q.Set("redirect_uri", other) }); u.Path != "/oauth/consent" || u.Query().Get("error") != "invalid_redirect_uri" {
			t.Errorf("redirect %s: %v", other, u)
		}
	}
	t.Setenv("BROWSER_EXTENSION_IDS", "abcdefghijklmnopabcdefghijklmnop")
	if u := authorize(func(q url.Values) {
		q.Set("redirect_uri", "https://abcdefghijklmnopabcdefghijklmnop.chromiumapp.org/")
	}); u.Path != "/oauth/consent" || u.Query().Get("request") == "" {
		t.Errorf("a configured extension id: %v", u)
	}

	// The extension's tokens are never for /mcp.
	if u := authorize(func(q url.Values) { q.Set("resource", "https://papers.example/mcp") }); u.Query().Get("error") != "invalid_target" {
		t.Errorf("extension asking for /mcp: %v", u)
	}
	code := f.authorizeExtension(verifier)
	if status, out := f.exchangeExtension(code, verifier, "https://papers.example/mcp"); status != http.StatusBadRequest || out["error"] != "invalid_target" {
		t.Errorf("exchange for /mcp: %d %v", status, out)
	}

	// A client that registered itself with an extension's redirect URL is
	// shown by that URL's host, never as "the extension in this browser":
	// another extension cannot dress a request for the MCP tools up as the
	// real extension's sign-in.
	lookalike := "https://abcdefghijklmnopabcdefghijklmnop.chromiumapp.org/"
	lookalikeID := f.register(lookalike)
	q0 := url.Values{
		"response_type": {"code"}, "client_id": {lookalikeID}, "redirect_uri": {lookalike},
		"code_challenge": {challengeOf(verifier)}, "code_challenge_method": {"S256"},
	}
	w0 := f.do(http.MethodGet, "/api/oauth/authorize?"+q0.Encode(), "", "", false)
	loc0, _ := url.Parse(w0.Header().Get("Location"))
	w0 = f.do(http.MethodGet, "/api/oauth/requests/"+loc0.Query().Get("request"), "", "", true)
	if !strings.Contains(w0.Body.String(), `"kind":"web"`) || !strings.Contains(w0.Body.String(), `"target":"abcdefghijklmnopabcdefghijklmnop.chromiumapp.org"`) {
		t.Errorf("registered client with an extension redirect: %s", w0.Body)
	}

	// A client that registered itself gets the MCP tools, whatever scope it
	// asks for, and never the extension's: its name is only its own claim.
	clientID := f.register("http://127.0.0.1:5555/callback")
	q := url.Values{
		"response_type": {"code"}, "client_id": {clientID}, "redirect_uri": {"http://127.0.0.1:5555/callback"},
		"code_challenge": {challengeOf(verifier)}, "code_challenge_method": {"S256"}, "scope": {"extension"},
	}
	w := f.do(http.MethodGet, "/api/oauth/authorize?"+q.Encode(), "", "", false)
	loc, _ := url.Parse(w.Header().Get("Location"))
	w = f.do(http.MethodGet, "/api/oauth/requests/"+loc.Query().Get("request"), "", "", true)
	if !strings.Contains(w.Body.String(), `"scope":"mcp"`) || !strings.Contains(w.Body.String(), `"first_party":false`) {
		t.Errorf("registered client asking for the extension scope: %s", w.Body)
	}
}
