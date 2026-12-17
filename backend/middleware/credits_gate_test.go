package middleware

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/Jumpst3r/amberglow/backend/db"
)

// The door refuses a route that needs AI credits once the allowance, holds
// in force counted, cannot cover its main call, and lets every other route
// (an upload, a stored summary) in whatever is left.
func TestCreditsGate(t *testing.T) {
	dsn := os.Getenv("TEST_POSTGRES_URL")
	if dsn == "" {
		t.Skip("TEST_POSTGRES_URL not set; skipping database integration test")
	}
	if db.DB == nil {
		if err := db.Connect(dsn); err != nil {
			t.Fatal(err)
		}
		// The rate-limit tests in this package expect no database (they
		// exercise the in-process fallback): leave none behind.
		t.Cleanup(func() {
			_ = db.DB.Close()
			db.DB = nil
		})
	}
	user := "gate-" + uuid.NewString() + "@example.test"
	cleanup := func() {
		for _, q := range []string{
			`DELETE FROM ai_usage_events WHERE charged_user_id = $1`,
			`DELETE FROM ai_credit_holds WHERE user_id = $1`,
			`DELETE FROM users WHERE user_id = $1`,
		} {
			_, _ = db.DB.Exec(q, user)
		}
	}
	cleanup()
	t.Cleanup(cleanup)
	if _, _, err := db.UpsertUser(user, user, true); err != nil {
		t.Fatal(err)
	}
	credits := int64(10)
	if err := db.SetUserLimits(user, db.UserLimits{MonthlyAICredits: &credits}); err != nil {
		t.Fatal(err)
	}

	gin.SetMode(gin.TestMode)
	route := func(limit Limit) *gin.Engine {
		r := gin.New()
		r.GET("/t", func(c *gin.Context) {
			c.Set(userClaimsKey, &UserClaims{Email: user, Status: "approved", Role: "user"})
		}, RateLimiter(limit), func(c *gin.Context) { c.Status(http.StatusOK) })
		return r
	}
	call := func(r *gin.Engine) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/t", nil))
		return w
	}
	ask := route(Limit{Name: "test.ask-" + user, Credits: CreditsAnswer, RPS: 100, Burst: 100, Cost: 1})
	upload := route(Limit{Name: "test.upload-" + user, RPS: 100, Burst: 100, Cost: 1})

	if w := call(ask); w.Code != http.StatusOK {
		t.Fatalf("fresh allowance: %d", w.Code)
	}
	// A hold in force takes the last of it: nothing fits.
	if _, err := db.DB.Exec(`INSERT INTO ai_usage_events (charged_user_id, provider, estimated_cost_micros) VALUES ($1, 'test', 6000)`, user); err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB.Exec(`INSERT INTO ai_credit_holds (user_id, cost_micros, expires_at) VALUES ($1, 4000, NOW() + INTERVAL '1 minute')`, user); err != nil {
		t.Fatal(err)
	}
	w := call(ask)
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("used up: %d, want 429", w.Code)
	}
	var body map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	if body["code"] != AICreditsExhaustedCode || !strings.Contains(body["error"].(string), "AI credits") || body["resets_at"] == "" {
		t.Fatalf("refusal body = %v", body)
	}
	if w := call(upload); w.Code != http.StatusOK {
		t.Fatalf("a route without a credits gate was refused: %d", w.Code)
	}
	// The call finishes for less than it held: room again.
	if _, err := db.DB.Exec(`DELETE FROM ai_credit_holds WHERE user_id = $1`, user); err != nil {
		t.Fatal(err)
	}
	if w := call(ask); w.Code != http.StatusOK {
		t.Fatalf("after the hold was released: %d", w.Code)
	}
}

// An allowance that cannot be read turns the request away with 503 and a
// retryable code, not with 429 "used up", and never lets it in.
func TestCreditsGateFailsClosed(t *testing.T) {
	broken, err := sql.Open("postgres", "postgres://nobody@127.0.0.1:1/none?sslmode=disable&connect_timeout=1")
	if err != nil {
		t.Fatal(err)
	}
	prev := db.DB
	db.DB = broken
	t.Cleanup(func() {
		db.DB = prev
		_ = broken.Close()
	})
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/t", nil)
	c.Set(userClaimsKey, &UserClaims{Email: "gate-down-" + uuid.NewString() + "@example.test", Status: "approved", Role: "user"})
	if allowedByAICredits(c, CreditsAnswer) {
		t.Fatal("a request whose allowance cannot be read was let in")
	}
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", w.Code)
	}
	var body map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	if body["code"] != AICreditsUnavailableCode {
		t.Fatalf("refusal body = %v", body)
	}
}
