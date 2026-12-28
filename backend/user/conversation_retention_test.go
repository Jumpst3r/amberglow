package user

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/middleware"
)

// The setting says what turning it on would delete, deletes it when turned
// on, and does nothing for a body that names no choice.
func TestAutoDeleteConversationsSetting(t *testing.T) {
	requireTestDB(t)
	const email = "retention-handler@example.com"
	cleanup := func() {
		db.DB.Exec(`DELETE FROM conversations WHERE user_email = $1`, email)
		db.DB.Exec(`DELETE FROM user_preferences WHERE user_id = $1`, email)
	}
	cleanup()
	t.Cleanup(cleanup)
	add := func(age string) {
		t.Helper()
		if _, err := db.DB.Exec(`INSERT INTO conversations (id, user_email, query, created_at) VALUES (gen_random_uuid(), $1, 'q', NOW() - $2::interval)`, email, age); err != nil {
			t.Fatal(err)
		}
	}
	count := func() (n int) {
		t.Helper()
		if err := db.DB.QueryRow(`SELECT COUNT(*) FROM conversations WHERE user_email = $1`, email).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	add("4 months")
	add("1 day")

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) { c.Set("user", &middleware.UserClaims{Email: email}) })
	r.GET("/pref", getAutoDeleteConversationsHandler)
	r.PUT("/pref", putAutoDeleteConversationsHandler)
	call := func(method, body string, want int) map[string]any {
		t.Helper()
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(method, "/pref", strings.NewReader(body)))
		if w.Code != want {
			t.Fatalf("%s %s: status %d, want %d: %s", method, body, w.Code, want, w.Body)
		}
		var got map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		return got
	}

	if got := call(http.MethodGet, "", http.StatusOK); got["enabled"] != false || got["due"] != 1.0 {
		t.Fatalf("before = %v, want off with 1 due", got)
	}
	call(http.MethodPut, `{}`, http.StatusBadRequest)
	if count() != 2 {
		t.Fatal("a body without a choice deleted something")
	}
	if got := call(http.MethodPut, `{"enabled":true}`, http.StatusOK); got["enabled"] != true || got["deleted"] != 1.0 {
		t.Fatalf("turning on = %v, want 1 deleted", got)
	}
	if got := call(http.MethodGet, "", http.StatusOK); got["enabled"] != true || got["due"] != 0.0 {
		t.Fatalf("after = %v, want on with none due", got)
	}

	// The sweep takes what has become old since.
	add("4 months")
	sweepOldConversations()
	if n := count(); n != 1 {
		t.Fatalf("%d conversations after the sweep, want the recent one", n)
	}

	call(http.MethodPut, `{"enabled":false}`, http.StatusOK)
	add("4 months")
	sweepOldConversations()
	if n := count(); n != 2 {
		t.Fatalf("%d conversations after a sweep with the setting off, want 2", n)
	}
}
