package admin

import (
	"testing"

	"github.com/gin-gonic/gin"
)

// Keep the console's routes covered: a typo in a registration would otherwise
// only show up as a 404 in the admin console.
func TestAdminRoutesRegistered(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	RegisterRoutes(router.Group("/api/admin"))

	routes := map[string]bool{}
	for _, route := range router.Routes() {
		routes[route.Method+" "+route.Path] = true
	}
	for _, want := range []string{
		"PUT /api/admin/documents/:id/license",
		"POST /api/admin/refresh-metadata",
		"GET /api/admin/refresh-metadata",
		"POST /api/admin/backfill-metadata",
		"GET /api/admin/backfill-metadata",
		"POST /api/admin/users/:id/approve",
		"POST /api/admin/users/:id/reject",
		"POST /api/admin/users/:id/suspend",
		"POST /api/admin/users/:id/unsuspend",
		"POST /api/admin/users/:id/revoke-sessions",
		"PUT /api/admin/users/:id/limits",
		"GET /api/admin/users/:id/export",
		"GET /api/admin/users/:id/detail",
		"DELETE /api/admin/users/:id",
		"GET /api/admin/users-overview",
		"GET /api/admin/invites",
		"POST /api/admin/invites",
		"POST /api/admin/invites/:id/revoke",
		"GET /api/admin/audit",
		"GET /api/admin/attention",
		"POST /api/admin/backfill-metadata/cancel",
		"POST /api/admin/refresh-metadata/cancel",
		"PUT /api/admin/job-schedules/:kind",
		"GET /api/admin/ingest",
		"GET /api/admin/chunk-stats",
		"POST /api/admin/failed-jobs/:id/retry",
		"POST /api/admin/failed-jobs/dismiss",
		"GET /api/admin/model-status",
		"POST /api/admin/model-status/check",
		"GET /api/admin/model-runtime",
	} {
		if !routes[want] {
			t.Errorf("expected route %q to be registered", want)
		}
	}
}
