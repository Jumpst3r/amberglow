package admin

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/db"
)

func testRouter(t *testing.T) *gin.Engine {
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
	gin.SetMode(gin.TestMode)
	r := gin.New()
	RegisterRoutes(r.Group("/api/admin"))
	return r
}

func do(r *gin.Engine, method, path, body string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	return w
}

func TestAdminUserEndpoints(t *testing.T) {
	r := testRouter(t)
	t.Setenv("ADMIN_USERS", "the-admin")
	const user = "handler-user@example.test"
	cleanup := func() {
		for _, q := range []string{`DELETE FROM admin_audit WHERE target = $1`, `DELETE FROM user_notifications WHERE user_id = $1`, `DELETE FROM legal_acceptances WHERE user_id = $1`, `DELETE FROM users WHERE user_id = $1`} {
			_, _ = db.DB.Exec(q, user)
		}
	}
	cleanup()
	t.Cleanup(cleanup)
	if _, _, err := db.UpsertUser(user, user, false); err != nil {
		t.Fatal(err)
	}

	if w := do(r, "POST", "/api/admin/users/the-admin/suspend", ""); w.Code != http.StatusBadRequest {
		t.Errorf("suspending an admin: %d", w.Code)
	}
	if w := do(r, "POST", "/api/admin/users/"+user+"/suspend", ""); w.Code != http.StatusConflict {
		t.Errorf("suspending a pending user: %d %s", w.Code, w.Body)
	}
	// Without a consent gate (ext.Consent) a new sign-up is approved as it
	// is: there are no documents for it to accept first.
	if w := do(r, "POST", "/api/admin/users/"+user+"/approve", ""); w.Code != http.StatusOK {
		t.Fatalf("approve: %d %s", w.Code, w.Body)
	}
	if n, _ := db.CountDirectNotificationsSince(user, zeroTime); n != 1 {
		t.Errorf("approval notification count = %d, want 1", n)
	}
	if w := do(r, "POST", "/api/admin/users/"+user+"/suspend", ""); w.Code != http.StatusOK {
		t.Fatalf("suspend: %d %s", w.Code, w.Body)
	}
	if w := do(r, "PUT", "/api/admin/users/"+user+"/limits", `{"storage_limit_bytes": 1048576, "monthly_token_limit": null}`); w.Code != http.StatusOK {
		t.Fatalf("limits: %d %s", w.Code, w.Body)
	}
	if w := do(r, "PUT", "/api/admin/users/"+user+"/limits", `{"storage_limit_bytes": -1}`); w.Code != http.StatusBadRequest {
		t.Errorf("negative limit: %d", w.Code)
	}
	if w := do(r, "GET", "/api/admin/users/"+user+"/detail", ""); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"status":"suspended"`) {
		t.Fatalf("detail: %d %s", w.Code, w.Body)
	}
	if w := do(r, "DELETE", "/api/admin/users/"+user, ""); w.Code != http.StatusBadRequest {
		t.Errorf("delete without confirm: %d", w.Code)
	}
	w := do(r, "GET", "/api/admin/audit?target="+user, "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "user.suspend") || !strings.Contains(w.Body.String(), "user.limits") {
		t.Fatalf("audit: %d %s", w.Code, w.Body)
	}
	for _, path := range []string{"/api/admin/users-overview", "/api/admin/attention", "/api/admin/invites"} {
		if w := do(r, "GET", path, ""); w.Code != http.StatusOK {
			t.Errorf("GET %s: %d %s", path, w.Code, w.Body)
		}
	}
	w = do(r, "POST", "/api/admin/invites", `{"label":"Test link","max_uses":3}`)
	if w.Code != http.StatusOK {
		t.Fatalf("create invite: %d %s", w.Code, w.Body)
	}
	_, _ = db.DB.Exec(`DELETE FROM invite_links WHERE label = 'Test link'`)
}

var zeroTime time.Time
