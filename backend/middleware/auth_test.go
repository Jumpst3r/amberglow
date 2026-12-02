package middleware

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/db"
)

// approvedRouter serves one route behind ApprovedRequired, for a principal with
// the given status (or no principal at all when status is "").
func approvedRouter(status string) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		if status != "" {
			c.Set(userClaimsKey, &UserClaims{Email: "reader", Status: status})
		}
		c.Next()
	})
	r.Use(ApprovedRequired())
	r.GET("/thing", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"ok": true}) })
	return r
}

func TestApprovedRequiredAllowsApproved(t *testing.T) {
	w := httptest.NewRecorder()
	approvedRouter(db.UserStatusApproved).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/thing", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("approved account: got %d, want 200", w.Code)
	}
}

func TestApprovedRequiredRejectsPendingWithCode(t *testing.T) {
	w := httptest.NewRecorder()
	approvedRouter(db.UserStatusPending).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/thing", nil))
	if w.Code != http.StatusForbidden {
		t.Fatalf("pending account: got %d, want 403", w.Code)
	}
	// The frontend's pending screen keys off this code.
	var body struct{ Code string }
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	if body.Code != "pending_approval" {
		t.Errorf("pending account: got code %q, want pending_approval", body.Code)
	}
}

// The gate is an allowlist: a status that is neither "approved" nor "pending"
// must deny rather than fall through, which is how a stale or hand-edited
// status used to keep access (TR-001).
func TestApprovedRequiredRejectsUnknownStatus(t *testing.T) {
	for _, status := range []string{db.UserStatusRejected, "suspended", "deleted", "APPROVED"} {
		w := httptest.NewRecorder()
		approvedRouter(status).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/thing", nil))
		if w.Code != http.StatusForbidden {
			t.Errorf("status %q: got %d, want 403", status, w.Code)
		}
	}
}

// With no principal the gate defers: AuthRequired owns the 401 on routes that
// need one, and public routes stay public.
func TestApprovedRequiredIgnoresAnonymous(t *testing.T) {
	w := httptest.NewRecorder()
	approvedRouter("").ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/thing", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("anonymous: got %d, want 200", w.Code)
	}
}

func TestSharingAllowedRefusesSingleUser(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.POST("/x", SharingAllowed(), func(c *gin.Context) { c.Status(http.StatusOK) })
	for _, tc := range []struct {
		single bool
		want   int
	}{{false, http.StatusOK}, {true, http.StatusForbidden}} {
		SingleUser = tc.single
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/x", nil))
		if w.Code != tc.want {
			t.Errorf("single=%v: %d, want %d", tc.single, w.Code, tc.want)
		}
	}
	SingleUser = false
}
