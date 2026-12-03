package reqstats

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/ext"
)

// Route tallies are kept only while something reads them.
func TestMiddlewareRecordsOnlyWithAnalytics(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(Middleware())
	r.GET("/gate-test", func(c *gin.Context) { c.Status(http.StatusOK) })
	count := func() int {
		mu.Lock()
		defer mu.Unlock()
		n := 0
		for k := range tallies {
			if k.route == "/gate-test" {
				n++
			}
		}
		return n
	}
	prev := ext.RecordAnalytics
	t.Cleanup(func() { ext.RecordAnalytics = prev })

	ext.RecordAnalytics = false
	r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/gate-test", nil))
	if count() != 0 {
		t.Error("recorded with analytics off")
	}
	ext.RecordAnalytics = true
	r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/gate-test", nil))
	if count() != 1 {
		t.Error("not recorded with analytics on")
	}
}
