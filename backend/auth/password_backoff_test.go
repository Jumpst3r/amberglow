package auth

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func TestPasswordFailuresBackOff(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	b := &loginBackoff{now: func() time.Time { return now }}

	for i := 0; i < passwordFreeFailures; i++ {
		b.fail()
	}
	if d := b.wait(); d != 0 {
		t.Fatalf("after %d failures: shut for %s; want open", passwordFreeFailures, d)
	}
	for i, want := range []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second} {
		b.fail()
		if d := b.wait(); d != want {
			t.Fatalf("failure %d past the free ones: shut for %s; want %s", i+1, d, want)
		}
	}
	for range 20 {
		b.fail()
	}
	if d := b.wait(); d != passwordMaxBackoff {
		t.Fatalf("many failures: shut for %s; want the cap %s", d, passwordMaxBackoff)
	}
	now = now.Add(passwordMaxBackoff)
	if d := b.wait(); d != 0 {
		t.Fatalf("after the backoff: shut for %s", d)
	}
	// Failures are forgotten after a quiet spell.
	now = now.Add(passwordFailureMemory + time.Second)
	b.fail()
	if d := b.wait(); d != 0 || b.failures != 1 {
		t.Fatalf("after a quiet spell: shut for %s with %d failures", d, b.failures)
	}
	b.reset()
	if b.failures != 0 || b.wait() != 0 {
		t.Fatal("reset left failures behind")
	}
}

// Wrong passwords from many addresses shut the sign-in for everyone, and
// while it is shut even the right password is not checked.
func TestPasswordSignInSharedBackoff(t *testing.T) {
	gin.SetMode(gin.TestMode)
	providers = nil
	t.Setenv("AMBERGLOW_PASSWORD", "s3cret")
	initPassword()
	old := passwordFailures
	passwordFailures = &loginBackoff{now: time.Now}
	t.Cleanup(func() { passwordDigest = nil; passwordFailures = old })

	r := gin.New()
	r.POST("/p", passwordLoginHandler)
	post := func(i int, pw string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/p", strings.NewReader(`{"password":"`+pw+`"}`))
		req.Header.Set("Content-Type", "application/json")
		req.RemoteAddr = "198.51.100." + strconv.Itoa(i%250+1) + ":1234"
		r.ServeHTTP(w, req)
		return w
	}
	for i := 0; i <= passwordFreeFailures; i++ {
		if w := post(i, "wrong"); w.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d: %d; want 401", i, w.Code)
		}
	}
	w := post(99, "s3cret")
	if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") == "" {
		t.Fatalf("while shut: %d (Retry-After %q); want 429 with Retry-After", w.Code, w.Header().Get("Retry-After"))
	}
}
