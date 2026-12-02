package user

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

// buildRouter registers every route this package owns onto a throwaway engine.
func buildRouter(t *testing.T) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	defer func() {
		if p := recover(); p != nil {
			t.Fatalf("route registration panicked: %v", p)
		}
	}()
	RegisterRoutes(r.Group("/api/user"))
	RegisterTaxonomyRoutes(r.Group("/api/taxonomy"))
	return r
}

// gin's radix router rejects some combinations of static and wildcard siblings
// — `/documents/version` next to `/documents/:id/summary`, say — and the
// failure mode is a panic when the process starts, not a compile error. This
// catches that at test time instead of in a deploy.
func TestRegisterRoutesDoesNotConflict(t *testing.T) {
	r := buildRouter(t)
	if len(r.Routes()) == 0 {
		t.Fatal("no routes registered")
	}
}

// Every route the package registers must be unique on (method, path). A
// duplicate is a silent bug: gin keeps the first handler and the second is
// dead code that looks registered.
func TestNoDuplicateRoutes(t *testing.T) {
	seen := map[string]bool{}
	for _, route := range buildRouter(t).Routes() {
		key := route.Method + " " + route.Path
		if seen[key] {
			t.Errorf("route %s is registered more than once", key)
		}
		seen[key] = true
	}
}

// Routes added by this review must actually be reachable — a typo in the path
// would otherwise only surface as a 404 in the browser.
func TestExpectedRoutesRegistered(t *testing.T) {
	want := []string{
		"GET /api/user/search",
		"GET /api/user/storage",
		"GET /api/user/documents/version",
		"POST /api/user/documents/:id/chat",
		"GET /api/user/documents/:id/bib",
		"POST /api/user/add-reference",
		"POST /api/user/add-web-page",
		"POST /api/user/documents/:id/attach-pdf",
		"POST /api/user/documents/bib",
		"POST /api/user/documents/tags/bulk",
		"PUT /api/user/documents/read-later/bulk",
		"GET /api/user/tags/:tagId/bib",
		"POST /api/user/documents/:id/published-version",
		"DELETE /api/user/documents/:id/published-version",
		"GET /api/user/bib-feeds/:scope",
		"POST /api/user/citations/csl",
		"GET /api/user/citations/index",
		"POST /api/user/bib-feeds/:scope",
		"DELETE /api/user/bib-feeds/:scope",
		"GET /api/user/collections/:name/bib",
		"PATCH /api/user/collections/:name/parent",
		"PATCH /api/user/collections/order",
		"PATCH /api/user/collections/:name/archive",
		"GET /api/user/preferences/collapsed-collections",
		"PUT /api/user/preferences/collapsed-collections",
		"DELETE /api/user/documents/:id/duplicate-flag",
		"GET /api/user/notifications",
		"POST /api/user/notifications/seen",
		"GET /api/user/discovery-collections",
		"GET /api/user/discovery-overview",
		"GET /api/user/paper-graph",
		"GET /api/user/paper-graph/citers",
		"GET /api/user/paper-graph/common",
		"GET /api/user/discovered-papers",
		"GET /api/user/discovery-insights",
		"POST /api/user/discovery-insights/refresh",
		"GET /api/user/discovery-feedback",
		"POST /api/user/discovery-feedback",
		"DELETE /api/user/discovery-feedback",
		"GET /api/user/discovery-authors",
		"POST /api/user/discovery-authors",
		"DELETE /api/user/discovery-authors/:id",
		"GET /api/user/documents/trash",
		"POST /api/user/documents/trash/empty",
		"POST /api/user/documents/:id/restore",
		"DELETE /api/user/documents/:id/purge",
		// Settings: the third-party opt-outs write here rather than through
		// PUT /profile, which completes onboarding as a side effect.
		"GET /api/user/integrations",
		"PATCH /api/user/integrations",
		// Appearance preferences that follow the account between machines.
		"GET /api/user/preferences/ui",
		"PUT /api/user/preferences/ui",
		// The welcome tour can be put back now, not just dismissed.
		"DELETE /api/user/preferences/tour-dismissed",
		// The counterpart to DELETE /account.
		"GET /api/user/export",
	}
	got := map[string]bool{}
	for _, route := range buildRouter(t).Routes() {
		got[route.Method+" "+route.Path] = true
	}
	for _, w := range want {
		if !got[w] {
			t.Errorf("expected route %q to be registered", w)
		}
	}
}

// Why the collection routes take an id in their :name segment.
//
// gin matches on the decoded request path, so a collection path with a "/" in
// it does not survive a URL segment however it is escaped — it splits into two
// segments and matches nothing. The library therefore addresses a nested
// collection by id, and this test is here so that constraint is discovered at
// test time if anyone tries to go back to names.
func TestAnEscapedSeparatorDoesNotRouteAsOneSegment(t *testing.T) {
	r := buildRouter(t)
	req := httptest.NewRequest(http.MethodGet, "/api/user/collections/Thesis%2FRelated%20Work/bib", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Errorf("a path with an escaped separator returned %d; if this now routes, "+
			"the id-addressing in resolveOwnedCollection can be revisited", w.Code)
	}
}

// Nothing in this package may register an admin-only path: these routes are
// mounted behind AuthRequired + ApprovedRequired, not AdminRequired.
func TestNoAdminPathsOnTheUserSurface(t *testing.T) {
	for _, route := range buildRouter(t).Routes() {
		if strings.Contains(route.Path, "/admin") {
			t.Errorf("admin path %s registered on the user surface", route.Path)
		}
	}
}
