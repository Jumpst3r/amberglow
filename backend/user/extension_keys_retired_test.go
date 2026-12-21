package user

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

// The browser extension signs in through OAuth now: no setup key is issued
// for it, whatever the request names. Only the Word add-in's dialog creates
// keys, with the citations purpose.
func TestBrowserExtensionKeysAreNoLongerIssued(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.POST("/extension-tokens", createExtensionTokenHandler)
	for _, body := range []string{`{}`, `{"name":"Laptop"}`, `{"purpose":""}`, `{"purpose":"extension"}`} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/extension-tokens", strings.NewReader(body)))
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "setup_keys_retired") {
			t.Errorf("%s: %d %s", body, w.Code, w.Body)
		}
	}
}
