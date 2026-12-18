package auth

import (
	"net/http"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/middleware"
)

// refresh-status renews a session but keeps its sign-in time, and a session
// past SESSION_MAX_AGE_DAYS is not renewed.
func TestRefreshStatusKeepsSessionAge(t *testing.T) {
	e := newFlowEnv(t)
	t.Setenv("SESSION_MAX_AGE_DAYS", "2")
	b, userID := e.signedInBrowser(t)
	before, err := middleware.ParseJWT(b.cookies["auth_token"], middleware.SessionAudience)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(1100 * time.Millisecond) // a later issue time than the sign-in
	if w := e.do(b, http.MethodGet, "/api/auth/refresh-status"); w.Code != http.StatusOK {
		t.Fatalf("refresh: %d %s", w.Code, w.Body.String())
	}
	after, err := middleware.ParseJWT(b.cookies["auth_token"], middleware.SessionAudience)
	if err != nil {
		t.Fatal(err)
	}
	if !after.IssuedAt.After(before.IssuedAt.Time) || !after.AuthTime.Equal(before.AuthTime.Time) {
		t.Fatalf("refresh: iat %v -> %v, auth_time %v -> %v (want a new iat, the same auth_time)", before.IssuedAt, after.IssuedAt, before.AuthTime, after.AuthTime)
	}

	// The same session three days after sign-in.
	tv, err := db.GetTokenVersion(userID)
	if err != nil {
		t.Fatal(err)
	}
	old := *after
	old.AuthTime = jwt.NewNumericDate(time.Now().Add(-72 * time.Hour))
	raw, err := jwt.NewWithClaims(jwt.SigningMethodHS256, old).SignedString([]byte("test-secret"))
	if err != nil {
		t.Fatal(err)
	}
	if old.TokenVersion != tv {
		t.Fatalf("token version %d, want %d", old.TokenVersion, tv)
	}
	b.cookies["auth_token"] = raw
	if w := e.do(b, http.MethodGet, "/api/auth/refresh-status"); w.Code != http.StatusUnauthorized {
		t.Fatalf("refresh of a session past its maximum age: %d %s", w.Code, w.Body.String())
	}
}
