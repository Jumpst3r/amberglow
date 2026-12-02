package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

// newGuardedRouter builds a router whose routes mirror the shapes an extension
// token might be pointed at: the two it is meant for, and a few it must not
// reach. ext is the extension principal for the request, or nil for a cookie
// session.
func newGuardedRouter(ext *ExtensionAuth) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set(userClaimsKey, &UserClaims{Email: "reader", Status: "approved"})
		if ext != nil {
			c.Set(extensionAuthKey, ext)
		}
		c.Next()
	})
	r.Use(ExtensionScopeGuard())

	ok := func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"ok": true}) }
	r.GET("/api/user/collections", ok)
	r.POST("/api/user/collections", ok)
	r.GET("/api/user/documents/by-source-url", ok)
	r.POST("/api/user/extension-import", ok)
	r.POST("/api/auth/token", ok)
	r.POST("/api/auth/revoke-tokens", ok)
	r.POST("/api/user/extension-tokens", ok)
	r.GET("/api/user/export", ok)
	r.DELETE("/api/user/account", ok)
	r.Any("/mcp", ok)
	r.GET("/api/user/search", ok)
	r.POST("/api/user/citations/csl", ok)
	r.GET("/api/user/citations/recent", ok)
	r.GET("/api/user/citations/index", ok)
	r.DELETE("/api/user/addin-key", ok)
	r.DELETE("/api/user/extension-tokens/:id", ok)
	r.GET("/api/user/documents/:id/pdf", ok)
	return r
}

func do(r *gin.Engine, method, path string) int {
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(method, path, nil))
	return w.Code
}

func TestExtensionScopeGuardAllowsExtensionWork(t *testing.T) {
	r := newGuardedRouter(&ExtensionAuth{TokenID: "t1", Scopes: DefaultExtensionScopes})
	cases := []struct{ method, path string }{
		{http.MethodGet, "/api/user/collections"},
		{http.MethodPost, "/api/user/collections"},
		{http.MethodGet, "/api/user/documents/by-source-url?url=https://example.org/a.pdf"},
		{http.MethodPost, "/api/user/extension-import"},
	}
	for _, tc := range cases {
		if got := do(r, tc.method, tc.path); got != http.StatusOK {
			t.Errorf("%s %s: got %d, want 200", tc.method, tc.path, got)
		}
	}
}

// The account-takeover surface TR-002 described: a stolen key must not be able
// to export the library, delete the account, launder itself into a JWT, clone
// itself, or drive the MCP endpoint.
func TestExtensionScopeGuardBlocksEverythingElse(t *testing.T) {
	r := newGuardedRouter(&ExtensionAuth{TokenID: "t1", Scopes: DefaultExtensionScopes})
	cases := []struct{ method, path string }{
		{http.MethodPost, "/api/auth/token"},
		{http.MethodPost, "/api/auth/revoke-tokens"},
		{http.MethodPost, "/api/user/extension-tokens"},
		{http.MethodGet, "/api/user/export"},
		{http.MethodDelete, "/api/user/account"},
		{http.MethodPost, "/mcp"},
		// Allowlisted path, wrong method.
		{http.MethodDelete, "/api/user/collections"},
	}
	for _, tc := range cases {
		if got := do(r, tc.method, tc.path); got != http.StatusForbidden {
			t.Errorf("%s %s: got %d, want 403", tc.method, tc.path, got)
		}
	}
}

func TestExtensionScopeGuardEnforcesScopes(t *testing.T) {
	// A read-only key may list collections but not create one or import.
	r := newGuardedRouter(&ExtensionAuth{TokenID: "t1", Scopes: []string{ScopeCollectionsRead}})
	if got := do(r, http.MethodGet, "/api/user/collections"); got != http.StatusOK {
		t.Errorf("GET collections with read scope: got %d, want 200", got)
	}
	if got := do(r, http.MethodPost, "/api/user/collections"); got != http.StatusForbidden {
		t.Errorf("POST collections without write scope: got %d, want 403", got)
	}
	if got := do(r, http.MethodPost, "/api/user/extension-import"); got != http.StatusForbidden {
		t.Errorf("import without import scope: got %d, want 403", got)
	}
}

func TestExtensionScopeGuardIgnoresCookieSessions(t *testing.T) {
	r := newGuardedRouter(nil)
	for _, path := range []string{"/api/auth/token", "/api/user/export", "/api/user/extension-tokens"} {
		method := http.MethodPost
		if path == "/api/user/export" {
			method = http.MethodGet
		}
		if got := do(r, method, path); got != http.StatusOK {
			t.Errorf("%s %s as cookie session: got %d, want 200", method, path, got)
		}
	}
}

// A trailing slash must not walk around the allowlist.
func TestExtensionScopeGuardNormalizesTrailingSlash(t *testing.T) {
	r := newGuardedRouter(&ExtensionAuth{TokenID: "t1", Scopes: DefaultExtensionScopes})
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/user/collections/", nil)
	r.ServeHTTP(w, req)
	// Gin redirects the trailing-slash form; what matters is that the guard did
	// not answer 403 for a route it should allow.
	if w.Code == http.StatusForbidden {
		t.Errorf("trailing slash on an allowlisted route: got 403")
	}
}

// A key issued for the Word or Google Docs add-in reaches search and CSL, and
// nothing the extension can: it must not become an import key by accident.
func TestExtensionScopeGuardConfinesCitationKeys(t *testing.T) {
	r := newGuardedRouter(&ExtensionAuth{TokenID: "t2", Scopes: CitationAddinScopes})
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/user/search?q=attention"},
		{http.MethodPost, "/api/user/citations/csl"},
		{http.MethodGet, "/api/user/citations/recent?limit=5"},
		{http.MethodGet, "/api/user/citations/index"},
		{http.MethodDelete, "/api/user/addin-key"},
	} {
		if got := do(r, tc.method, tc.path); got != http.StatusOK {
			t.Errorf("%s %s: got %d, want 200", tc.method, tc.path, got)
		}
	}
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/user/collections"},
		{http.MethodPost, "/api/user/extension-import"},
		{http.MethodGet, "/api/user/documents/abc/pdf"},
		{http.MethodGet, "/api/user/export"},
		{http.MethodPost, "/api/user/extension-tokens"},
		// It revokes itself through /addin-key, never another key by id.
		{http.MethodDelete, "/api/user/extension-tokens/other"},
		{http.MethodPost, "/mcp"},
	} {
		if got := do(r, tc.method, tc.path); got != http.StatusForbidden {
			t.Errorf("%s %s: got %d, want 403", tc.method, tc.path, got)
		}
	}

	// And the browser extension's own key cannot read citations.
	ext := newGuardedRouter(&ExtensionAuth{TokenID: "t1", Scopes: DefaultExtensionScopes})
	if got := do(ext, http.MethodPost, "/api/user/citations/csl"); got != http.StatusForbidden {
		t.Errorf("extension key on citations: got %d, want 403", got)
	}
}
