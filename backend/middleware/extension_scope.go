package middleware

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

// Scopes an extension token may carry. They exist so a stolen key buys the
// thief the extension's job — listing collections and importing a PDF — and
// nothing else: no export, no deletion, no sharing, no model-backed calls
// beyond a collection suggestion, no minting of further credentials.
const (
	ScopeCollectionsRead  = "collections:read"
	ScopeCollectionsWrite = "collections:write"
	ScopeDocumentsImport  = "documents:import"
	// ScopeCitationsRead is the Word and Google Docs add-ins' whole job:
	// search the library (by metadata only), list recent papers, fetch
	// CSL-JSON for the papers being cited, and revoke itself. It reads
	// metadata only, never a PDF, a note or a model.
	ScopeCitationsRead = "citations:read"
	// ScopeCollectionsSuggest lets the popup ask which collection a page's
	// paper belongs in. It is the one model-backed call an extension token
	// can make: a light-model classification of a title the extension
	// already holds, rate-limited like the other auxiliary AI calls. Tokens
	// minted before it existed lack it, and the extension falls back to
	// letting the import worker choose.
	ScopeCollectionsSuggest = "collections:suggest"
)

// ExtensionAudience is the only audience extension tokens are valid for. It is
// enforced as the allowlist below: a principal authenticated by an extension
// token may reach these routes and no others.
const ExtensionAudience = "extension"

// DefaultExtensionScopes is what the browser extension needs to do its work:
// read the collection tree, create a collection the user picks a new name for,
// and import a PDF (which includes the by-source-url precheck that lets it skip
// re-uploading a paper already in the library).
var DefaultExtensionScopes = []string{ScopeCollectionsRead, ScopeCollectionsWrite, ScopeDocumentsImport, ScopeCollectionsSuggest}

// CitationAddinScopes is what a key issued for the Word or Google Docs add-in
// carries, and nothing more: a key sitting in a shared document's host is
// worth only the library's bibliographic metadata.
var CitationAddinScopes = []string{ScopeCitationsRead}

// extensionRoute is one allowlisted method+path and the scope it requires.
type extensionRoute struct {
	method string
	path   string
	scope  string
}

// extensionAllowlist is exhaustive. Anything absent is refused for extension
// principals even when the same route is perfectly legal for a cookie session —
// notably /api/auth/token (which would launder a token into a 7-day JWT) and
// /api/user/extension-tokens (which would let a stolen key clone itself).
var extensionAllowlist = []extensionRoute{
	{http.MethodGet, "/api/user/collections", ScopeCollectionsRead},
	{http.MethodPost, "/api/user/collections", ScopeCollectionsWrite},
	{http.MethodPost, "/api/user/collections/suggest", ScopeCollectionsSuggest},
	{http.MethodGet, "/api/user/documents/by-source-url", ScopeDocumentsImport},
	{http.MethodPost, "/api/user/extension-import", ScopeDocumentsImport},
	{http.MethodGet, "/api/user/search", ScopeCitationsRead},
	{http.MethodPost, "/api/user/citations/csl", ScopeCitationsRead},
	{http.MethodGet, "/api/user/citations/recent", ScopeCitationsRead},
	{http.MethodGet, "/api/user/citations/index", ScopeCitationsRead},
	// A key may delete itself, never another: the handler takes the id
	// from the authenticated key, not the request.
	{http.MethodDelete, "/api/user/addin-key", ScopeCitationsRead},
}

// ExtensionScopeGuard confines extension-token principals to the allowlist
// above. It is a no-op for cookie and JWT sessions, and must run after Auth()
// and before any route is registered.
func ExtensionScopeGuard() gin.HandlerFunc {
	return func(c *gin.Context) {
		ext := GetExtensionAuth(c)
		if ext == nil {
			c.Next()
			return
		}

		path := strings.TrimSuffix(c.Request.URL.Path, "/")
		if path == "" {
			path = "/"
		}
		for _, r := range extensionAllowlist {
			if r.method != c.Request.Method || r.path != path {
				continue
			}
			if !hasScope(ext.Scopes, r.scope) {
				c.AbortWithStatusJSON(http.StatusForbidden, gin.H{
					"error": "extension token is missing the required scope",
					"code":  "insufficient_scope",
					"scope": r.scope,
				})
				return
			}
			c.Next()
			return
		}

		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{
			"error": "extension tokens cannot access this endpoint; sign in to the web app",
			"code":  "extension_token_not_permitted",
		})
	}
}

func hasScope(scopes []string, want string) bool {
	for _, s := range scopes {
		if s == want {
			return true
		}
	}
	return false
}
