package mcpauth

import (
	"crypto/sha1" //nolint:gosec // mirrors Firefox's redirect host derivation
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/middleware"
)

func TestValidRedirectURI(t *testing.T) {
	ok := []string{
		"https://claude.ai/api/mcp/auth_callback",
		"http://localhost:33418/callback",
		"http://127.0.0.1/cb",
		"http://[::1]:8080/cb",
		"cursor://anysphere.cursor-retrieval/oauth/user-amberglow/callback",
		"vscode://vscode.github-authentication/did-authenticate",
		"com.example.app:/oauth2redirect",
	}
	for _, u := range ok {
		if !validRedirectURI(u) {
			t.Errorf("refused %q", u)
		}
	}
	bad := []string{
		"",
		"http://example.com/cb",            // plain http off the machine
		"javascript:alert(1)",              // runs in this site
		"JavaScript:alert(1)",              // in any case
		"data:text/html,hi",                //
		"file:///etc/passwd",               //
		"https://example.com/cb#frag",      // fragments are not allowed
		"https://user:pw@example.com/cb",   // nor user info
		"https://example.com/c b",          // nor spaces
		"/relative/path",                   // nor relative URIs
		"https:///no-host",                 //
		"https://example.com/\tx",          // nor control characters
		"http://localhost.example.com/cb/", // not loopback
	}
	for _, u := range bad {
		if validRedirectURI(u) {
			t.Errorf("accepted %q", u)
		}
	}
}

func TestMatchRedirectURI(t *testing.T) {
	reg := []string{"http://127.0.0.1:5000/callback", "https://app.example/cb"}
	cases := []struct {
		req  string
		want string
		ok   bool
	}{
		{"https://app.example/cb", "https://app.example/cb", true},
		// Any port on a registered loopback address (RFC 8252 7.3).
		{"http://127.0.0.1:61234/callback", "http://127.0.0.1:61234/callback", true},
		{"http://127.0.0.1/callback", "http://127.0.0.1/callback", true},
		// But the same path, and the same address.
		{"http://127.0.0.1:61234/other", "", false},
		{"http://localhost:61234/callback", "", false},
		{"https://app.example/cb2", "", false},
		{"https://evil.example/cb", "", false},
		// Two registered: the request must name one.
		{"", "", false},
	}
	for _, c := range cases {
		got, ok := matchRedirectURI(reg, c.req)
		if got != c.want || ok != c.ok {
			t.Errorf("match(%q) = %q, %v; want %q, %v", c.req, got, ok, c.want, c.ok)
		}
	}
	if got, ok := matchRedirectURI([]string{"https://only.example/cb"}, ""); !ok || got != "https://only.example/cb" {
		t.Errorf("a single registered URI is the default: %q %v", got, ok)
	}
}

func TestCleanClientName(t *testing.T) {
	if got := cleanClientName("  Claude\u202e Code\n\x00 "); got != "Claude Code" {
		t.Errorf("got %q", got)
	}
	if got := cleanClientName(strings.Repeat("é", 300)); len([]rune(got)) != maxClientNameLen {
		t.Errorf("not bounded: %d runes", len([]rune(got)))
	}
}

func TestPublicOrigin(t *testing.T) {
	gin.SetMode(gin.TestMode)
	origin := func(setup func(*http.Request)) string {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "http://backend:8080/.well-known/oauth-protected-resource", nil)
		setup(c.Request)
		return PublicOrigin(c)
	}
	t.Setenv("FRONTEND_URL", "/")
	if got := origin(func(*http.Request) {}); got != "http://backend:8080" {
		t.Errorf("bare request: %q", got)
	}
	// The app's nginx passes the browser's host and scheme on.
	if got := origin(func(r *http.Request) {
		r.Header.Set("X-Forwarded-Host", "papers.example")
		r.Header.Set("X-Forwarded-Proto", "https")
	}); got != "https://papers.example" {
		t.Errorf("forwarded: %q", got)
	}
	// A TLS proxy in front of that nginx: FRONTEND_URL on the same host
	// settles the scheme.
	t.Setenv("FRONTEND_URL", "https://papers.example")
	if got := origin(func(r *http.Request) {
		r.Header.Set("X-Forwarded-Host", "papers.example")
		r.Header.Set("X-Forwarded-Proto", "http")
	}); got != "https://papers.example" {
		t.Errorf("FRONTEND_URL scheme: %q", got)
	}
	// A host that could break out of a quoted header value is not used.
	if got := origin(func(r *http.Request) { r.Header.Set("X-Forwarded-Host", `evil", x="y`) }); got != "http://localhost" {
		t.Errorf("hostile host: %q", got)
	}
	// The deployment's resolver comes first.
	prev := middleware.PublicHostResolver
	t.Cleanup(func() { middleware.PublicHostResolver = prev })
	middleware.PublicHostResolver = func(*gin.Context) (string, bool) { return "app.example", true }
	t.Setenv("FRONTEND_URL", "")
	if got := origin(func(r *http.Request) {
		r.Header.Set("X-Forwarded-Host", "other.example")
		r.Header.Set("X-Forwarded-Proto", "https")
	}); got != "https://app.example" {
		t.Errorf("resolver: %q", got)
	}
}

func TestWWWAuthenticateNamesTheMetadata(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/mcp", Challenge(), func(c *gin.Context) {
		WWWAuthenticate(c.Writer, c.Request, true)
		c.Status(http.StatusUnauthorized)
	})
	req := httptest.NewRequest(http.MethodGet, "/mcp", nil)
	req.Host = "papers.example"
	req.Header.Set("X-Forwarded-Proto", "https")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	want := `Bearer error="invalid_token", resource_metadata="https://papers.example/.well-known/oauth-protected-resource/mcp", scope="mcp"`
	if got := w.Header().Get("WWW-Authenticate"); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

func TestPKCE(t *testing.T) {
	verifier := strings.Repeat("a", 43)
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	if !validChallenge(challenge) || !validVerifier(verifier) || !pkceMatches(verifier, challenge) {
		t.Fatal("a matching pair was refused")
	}
	if pkceMatches(strings.Repeat("b", 43), challenge) {
		t.Error("another verifier matched")
	}
	if validVerifier("short") || validVerifier(strings.Repeat("a", 129)) || validVerifier(strings.Repeat("a", 42)+"!") {
		t.Error("an invalid verifier passed")
	}
}

func TestValidResource(t *testing.T) {
	for _, r := range []string{"", "https://amberglow.app/mcp", "http://localhost/mcp", "https://x.example/mcp/"} {
		if !validResource(Scope, r) {
			t.Errorf("refused %q", r)
		}
	}
	for _, r := range []string{"https://amberglow.app/", "https://amberglow.app/api", "ftp://x/mcp", "::"} {
		if validResource(Scope, r) {
			t.Errorf("accepted %q", r)
		}
	}
	// The extension's tokens are for the API, never /mcp.
	for _, r := range []string{"", "https://amberglow.app/api", "https://x.example/api/"} {
		if !validResource(ExtensionScope, r) {
			t.Errorf("extension: refused %q", r)
		}
	}
	for _, r := range []string{"https://amberglow.app/mcp", "https://amberglow.app/"} {
		if validResource(ExtensionScope, r) {
			t.Errorf("extension: accepted %q", r)
		}
	}
}

func TestExtensionRedirectURIs(t *testing.T) {
	t.Setenv(extensionIDsEnv, "abcdefghijklmnopabcdefghijklmnop, dev@example.test  not-an-id nbjbifokonhnlkhomcgfolpkepiaefjo")
	got := ExtensionRedirectURIs()
	want := []string{
		"https://nbjbifokonhnlkhomcgfolpkepiaefjo.chromiumapp.org/",
		// sha1("importer@amberglow.app"), as Firefox's identity.getRedirectURL derives it.
		"https://f735e2f9e2ee68841f800fffcc02da958ddf0110.extensions.allizom.org/",
		"https://abcdefghijklmnopabcdefghijklmnop.chromiumapp.org/",
		"https://" + sha1Hex("dev@example.test") + ".extensions.allizom.org/",
	}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("redirect URIs:\n got %v\nwant %v", got, want)
	}
	for _, uri := range got {
		if !validRedirectURI(uri) || !isExtensionRedirect(uri) {
			t.Errorf("%q is not a valid extension redirect", uri)
		}
	}
	for _, bad := range []string{"ABCDEFGHIJKLMNOPABCDEFGHIJKLMNOP", "abcdefghijklmnopabcdefghijklmnoq", "nope", "a@b/c", ""} {
		if _, ok := extensionRedirectURI(bad); ok {
			t.Errorf("accepted extension id %q", bad)
		}
	}
	if scopeOf(ExtensionClientID) != ExtensionScope || scopeOf("any-registered-client") != Scope {
		t.Error("scopeOf")
	}
}

func sha1Hex(s string) string {
	sum := sha1.Sum([]byte(s)) //nolint:gosec // test mirror of clients.go
	return hex.EncodeToString(sum[:])
}
