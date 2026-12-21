package middleware

import (
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestSameGeneration(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	user := &UserClaims{Email: "reader", TokenVersion: 3}
	if !SameGeneration(c, user, 3) {
		t.Error("a session on the current generation was refused")
	}
	if SameGeneration(c, user, 4) {
		t.Error("a session from before a revocation was accepted")
	}
	if SameGeneration(c, nil, 0) {
		t.Error("no user was accepted")
	}
	// An extension key carries no generation in its claims; its lookup
	// already compared the row's generation, uncached.
	c.Set(extensionAuthKey, &ExtensionAuth{TokenID: "t1"})
	if !SameGeneration(c, &UserClaims{Email: "reader"}, 4) {
		t.Error("an extension key's request was refused")
	}
}
