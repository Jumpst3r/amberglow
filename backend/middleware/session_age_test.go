package middleware

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
)

const sessionTestSecret = "test-secret-test-secret-test-secret"

// signClaims signs arbitrary session claims, as an older build would have.
func signClaims(t *testing.T, claims UserClaims) *UserClaims {
	t.Helper()
	raw, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(sessionTestSecret))
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := ParseJWT(raw, SessionAudience)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	return parsed
}

func sessionClaims(issued time.Time, authTime *time.Time) UserClaims {
	c := UserClaims{
		Email:  "ada",
		Status: "approved",
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    jwtIssuer,
			Audience:  jwt.ClaimStrings{SessionAudience},
			IssuedAt:  jwt.NewNumericDate(issued),
			ExpiresAt: jwt.NewNumericDate(issued.Add(SessionTTL)),
		},
	}
	if authTime != nil {
		c.AuthTime = jwt.NewNumericDate(*authTime)
	}
	return c
}

// A fresh sign-in records its time, and renewing keeps it.
func TestRenewKeepsSignInTime(t *testing.T) {
	t.Setenv("JWT_SECRET", sessionTestSecret)
	t.Setenv("SESSION_MAX_AGE_DAYS", "")
	tok, err := MintJWT(SessionAudience, "Ada", "ada", "", "user", "approved", 1, SessionTTL)
	if err != nil {
		t.Fatal(err)
	}
	first, err := ParseJWT(tok, SessionAudience)
	if err != nil || first.AuthTime == nil {
		t.Fatalf("fresh token: auth_time missing (%v)", err)
	}
	renewed, ttl, err := RenewSessionJWT(first, "user", "approved", 1)
	if err != nil {
		t.Fatal(err)
	}
	if ttl != SessionTTL {
		t.Errorf("ttl = %v, want %v", ttl, SessionTTL)
	}
	second, err := ParseJWT(renewed, SessionAudience)
	if err != nil {
		t.Fatal(err)
	}
	if !second.AuthTime.Equal(first.AuthTime.Time) {
		t.Errorf("auth_time changed on renewal: %v -> %v", first.AuthTime, second.AuthTime)
	}
}

// A session renewed every day still ends SessionMaxAge after sign-in: the
// last renewal expires then, and one after that is refused.
func TestRenewStopsAtMaxAge(t *testing.T) {
	t.Setenv("JWT_SECRET", sessionTestSecret)
	t.Setenv("SESSION_MAX_AGE_DAYS", "30")
	now := time.Now()

	nearlyOld := now.Add(-30*24*time.Hour + 2*time.Hour)
	old := signClaims(t, sessionClaims(now.Add(-time.Hour), &nearlyOld))
	tok, ttl, err := RenewSessionJWT(old, "user", "approved", 0)
	if err != nil {
		t.Fatal(err)
	}
	if ttl > 2*time.Hour || ttl < 2*time.Hour-time.Minute {
		t.Errorf("ttl = %v, want about 2h (capped by the maximum age)", ttl)
	}
	renewed, err := ParseJWT(tok, SessionAudience)
	if err != nil {
		t.Fatal(err)
	}
	if limit := nearlyOld.Add(30 * 24 * time.Hour); renewed.ExpiresAt.After(limit.Add(time.Second)) {
		t.Errorf("renewed token expires %v, after the session's end %v", renewed.ExpiresAt.Time, limit)
	}

	tooOld := now.Add(-30*24*time.Hour - time.Minute)
	expired := signClaims(t, sessionClaims(now.Add(-time.Hour), &tooOld))
	if _, _, err := RenewSessionJWT(expired, "user", "approved", 0); !errors.Is(err, ErrSessionTooOld) {
		t.Errorf("renewing a session past its maximum age: err = %v, want ErrSessionTooOld", err)
	}
}

// Tokens minted before auth_time existed count from their issue time, so
// open sessions are not all ended when the claim is introduced.
func TestLegacyTokenCountsFromIssueTime(t *testing.T) {
	t.Setenv("JWT_SECRET", sessionTestSecret)
	t.Setenv("SESSION_MAX_AGE_DAYS", "")
	issued := time.Now().Add(-3 * time.Hour).Truncate(time.Second)
	legacy := signClaims(t, sessionClaims(issued, nil))
	if got := legacy.SessionStart(); !got.Equal(issued) {
		t.Fatalf("SessionStart = %v, want the issue time %v", got, issued)
	}
	tok, _, err := RenewSessionJWT(legacy, "user", "approved", 0)
	if err != nil {
		t.Fatalf("renewing a legacy session: %v", err)
	}
	renewed, _ := ParseJWT(tok, SessionAudience)
	if renewed == nil || renewed.AuthTime == nil || !renewed.AuthTime.Equal(issued) {
		t.Fatalf("renewed legacy session should carry its issue time as auth_time: %+v", renewed)
	}
}

func TestSessionMaxAgeSetting(t *testing.T) {
	for _, c := range []struct {
		value   string
		want    time.Duration
		problem bool
	}{
		{"", DefaultSessionMaxAge, false},
		{"7", 7 * 24 * time.Hour, false},
		{" 90 ", 90 * 24 * time.Hour, false},
		{"0", DefaultSessionMaxAge, true},
		{"-3", DefaultSessionMaxAge, true},
		{"2w", DefaultSessionMaxAge, true},
	} {
		t.Setenv("SESSION_MAX_AGE_DAYS", c.value)
		if got := SessionMaxAge(); got != c.want {
			t.Errorf("%q: SessionMaxAge = %v, want %v", c.value, got, c.want)
		}
		if got := SessionMaxAgeProblem() != ""; got != c.problem {
			t.Errorf("%q: problem reported = %v, want %v", c.value, got, c.problem)
		}
	}
}

func TestJWTSecretProblem(t *testing.T) {
	t.Setenv("JWT_SECRET", "short-secret")
	p := JWTSecretProblem()
	if p == "" || strings.Contains(p, "short-secret") {
		t.Errorf("short secret: problem = %q (must be reported, without the secret)", p)
	}
	t.Setenv("JWT_SECRET", strings.Repeat("x", MinJWTSecretBytes))
	if p := JWTSecretProblem(); p != "" {
		t.Errorf("32-byte secret reported: %q", p)
	}
}

// A session cookie past the maximum age authenticates no one, even before
// its own expiry (the maximum may have been lowered since it was minted).
func TestAuthRefusesSessionPastMaxAge(t *testing.T) {
	t.Setenv("JWT_SECRET", sessionTestSecret)
	t.Setenv("SESSION_MAX_AGE_DAYS", "1")
	start := time.Now().Add(-25 * time.Hour)
	raw, err := jwt.NewWithClaims(jwt.SigningMethodHS256, sessionClaims(time.Now().Add(-time.Minute), &start)).SignedString([]byte(sessionTestSecret))
	if err != nil {
		t.Fatal(err)
	}
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(Auth())
	authed := false
	r.GET("/", func(c *gin.Context) { authed = GetUser(c) != nil })
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(&http.Cookie{Name: "auth_token", Value: raw})
	r.ServeHTTP(httptest.NewRecorder(), req)
	if authed {
		t.Fatal("a session past its maximum age authenticated")
	}
}

// A token minted from a session for another audience (an MCP token) keeps
// the session's sign-in time and expires no later than the session may last.
func TestSessionBoundTokenEndsWithTheSession(t *testing.T) {
	t.Setenv("JWT_SECRET", sessionTestSecret)
	t.Setenv("SESSION_MAX_AGE_DAYS", "30")
	week := 7 * 24 * time.Hour
	now := time.Now()

	// A fresh session: the full week.
	fresh := now.Add(-time.Hour)
	sess := signClaims(t, sessionClaims(fresh, &fresh))
	tok, ttl, err := MintSessionBoundJWT(sess, MCPAudience, "user", "approved", 1, week)
	if err != nil || ttl != week {
		t.Fatalf("fresh session: ttl %v, %v; want %v", ttl, err, week)
	}
	mcp, err := ParseJWT(tok, MCPAudience)
	if err != nil {
		t.Fatal(err)
	}
	if !mcp.AuthTime.Equal(fresh.Truncate(time.Second)) {
		t.Errorf("auth_time = %v; want the session's %v", mcp.AuthTime, fresh)
	}

	// A session with two days left: two days, not seven.
	old := now.Add(-28 * 24 * time.Hour)
	sess = signClaims(t, sessionClaims(now.Add(-time.Hour), &old))
	tok, ttl, err = MintSessionBoundJWT(sess, MCPAudience, "user", "approved", 1, week)
	if err != nil {
		t.Fatal(err)
	}
	if ttl > 2*24*time.Hour || ttl < 2*24*time.Hour-time.Minute {
		t.Errorf("ttl = %v; want about two days", ttl)
	}
	mcp, err = ParseJWT(tok, MCPAudience)
	if err != nil {
		t.Fatal(err)
	}
	if limit := old.Add(30 * 24 * time.Hour); mcp.ExpiresAt.After(limit.Add(time.Second)) {
		t.Errorf("expires %v, after the session's end %v", mcp.ExpiresAt, limit)
	}

	// A session at its maximum age mints nothing.
	ancient := now.Add(-31 * 24 * time.Hour)
	sess = signClaims(t, sessionClaims(now.Add(-time.Hour), &ancient))
	if _, _, err := MintSessionBoundJWT(sess, MCPAudience, "user", "approved", 1, week); !errors.Is(err, ErrSessionTooOld) {
		t.Errorf("session past its maximum age: %v; want ErrSessionTooOld", err)
	}
}
