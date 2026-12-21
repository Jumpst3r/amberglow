package auth

import (
	"encoding/json"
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

// A revocation made on another replica reaches this replica's cached session
// check only after a few seconds (db.sessionStateTTL). In that window the
// routes that mint credentials or renew the session must still refuse the
// revoked session, not copy the new token_version into a fresh credential.
func TestMintRoutesRefuseASessionRevokedOnAnotherReplica(t *testing.T) {
	e := newFlowEnv(t)
	b, userID := e.signedInBrowser(t)
	// This replica now has the current generation in its cache.
	if w := e.do(b, http.MethodGet, "/api/auth/refresh-status"); w.Code != http.StatusOK {
		t.Fatalf("refresh before the revocation: %d %s", w.Code, w.Body.String())
	}
	// "Revoke every token" on another replica: the row changes, this
	// replica's cache does not.
	if _, err := db.DB.Exec(`UPDATE users SET token_version = token_version + 1 WHERE user_id = $1`, userID); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/api/auth/token", "/api/auth/refresh-status"} {
		if w := e.do(b, http.MethodGet, path); w.Code != http.StatusUnauthorized {
			t.Errorf("%s with the revoked session: %d %s, want 401", path, w.Code, w.Body.String())
		}
	}
}

// An MCP token lasts no longer than the session that minted it may: a
// session a day short of SESSION_MAX_AGE_DAYS gets a one-day token, not a
// seven-day one.
func TestMCPTokenEndsWithTheSession(t *testing.T) {
	e := newFlowEnv(t)
	t.Setenv("SESSION_MAX_AGE_DAYS", "3")
	b, _ := e.signedInBrowser(t)
	sess, err := middleware.ParseJWT(b.cookies["auth_token"], middleware.SessionAudience)
	if err != nil {
		t.Fatal(err)
	}
	old := *sess
	signedIn := time.Now().Add(-48 * time.Hour)
	old.AuthTime = jwt.NewNumericDate(signedIn)
	raw, err := jwt.NewWithClaims(jwt.SigningMethodHS256, old).SignedString([]byte("test-secret"))
	if err != nil {
		t.Fatal(err)
	}
	b.cookies["auth_token"] = raw
	w := e.do(b, http.MethodGet, "/api/auth/token")
	if w.Code != http.StatusOK {
		t.Fatalf("token: %d %s", w.Code, w.Body.String())
	}
	var body struct{ Token string }
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	mcp, err := middleware.ParseJWT(body.Token, middleware.MCPAudience)
	if err != nil {
		t.Fatal(err)
	}
	if end := signedIn.Add(72 * time.Hour); mcp.ExpiresAt.After(end.Add(time.Second)) {
		t.Errorf("MCP token expires %v, after the session's end %v", mcp.ExpiresAt, end)
	}
}
