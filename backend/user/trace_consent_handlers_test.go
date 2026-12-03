package user

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/middleware"
)

// The settings page shows the debug-logging switch only where the server
// traces, so the consent read says whether it does. Tests run without a
// tracer, so it must say no.
func TestTraceContentConsentReportsTracing(t *testing.T) {
	requireTestDB(t)
	const email = "trace-consent-handler@example.com"
	if err := db.SetTraceContentConsent(email, true); err != nil {
		t.Fatal(err)
	}

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/trace-content", func(c *gin.Context) {
		c.Set("user", &middleware.UserClaims{Email: email})
		getTraceContentConsentHandler(c)
	})
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/trace-content", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	var got map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got["consent"] != true {
		t.Errorf("consent = %v, want true", got["consent"])
	}
	if got["tracing"] != false {
		t.Errorf("tracing = %v, want false with no tracer configured", got["tracing"])
	}
}
