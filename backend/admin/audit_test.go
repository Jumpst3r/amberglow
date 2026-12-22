package admin

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/db"
)

// A change is in the action log once: written by the middleware, or by the
// handler that says it wrote its own entry.
func TestActionLogRecordsAChangeOnce(t *testing.T) {
	testRouter(t) // connects to the database
	r := gin.New()
	r.Use(auditMutations())
	r.PUT("/api/admin/audit-once/plain/:id", func(c *gin.Context) { c.Status(http.StatusNoContent) })
	r.PUT("/api/admin/audit-once/own/:id", func(c *gin.Context) {
		if err := db.RecordAdminAction("", "audit_once.set", c.Param("id"), nil); err != nil {
			t.Error(err)
		}
		SelfAudited(c)
		c.Status(http.StatusNoContent)
	})
	for path, action := range map[string]string{"plain": "PUT /audit-once/plain/:id", "own": "audit_once.set"} {
		target := "audit-once-" + path
		clean := func() { _, _ = db.DB.Exec(`DELETE FROM admin_audit WHERE target = $1`, target) }
		clean()
		t.Cleanup(clean)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodPut, "/api/admin/audit-once/"+path+"/"+target, nil))
		entries, total, err := db.ListAdminActions(target, 10, 0)
		if err != nil {
			t.Fatal(err)
		}
		if total != 1 || entries[0].Action != action {
			t.Errorf("%s: %d entries %+v, want one %q", path, total, entries, action)
		}
	}
}
