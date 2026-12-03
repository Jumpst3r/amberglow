package middleware

import (
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// The token handed to an MCP agent and the browser's session cookie are
// different credentials. Each must be refused where the other is expected:
// an agent token that worked as a cookie would open the whole REST API, the
// admin console included, and could mint its own replacements.
func TestTokenAudiencesAreNotInterchangeable(t *testing.T) {
	t.Setenv("JWT_SECRET", "test-secret-test-secret-test-secret")

	mint := func(aud string) string {
		t.Helper()
		tok, err := MintJWT(aud, "Ada", "ada", "", "user", "approved", 3, time.Hour)
		if err != nil {
			t.Fatalf("MintJWT(%s): %v", aud, err)
		}
		return tok
	}
	session, agent := mint(SessionAudience), mint(MCPAudience)

	accepted := []struct{ name, token, audience string }{
		{"session as session", session, SessionAudience},
		{"agent token at /mcp", agent, MCPAudience},
	}
	for _, c := range accepted {
		claims, err := ParseJWT(c.token, c.audience)
		if err != nil {
			t.Errorf("%s: rejected: %v", c.name, err)
			continue
		}
		if claims.Email != "ada" || claims.TokenVersion != 3 {
			t.Errorf("%s: claims = %+v", c.name, claims)
		}
	}

	refused := []struct{ name, token, audience string }{
		{"agent token as session cookie", agent, SessionAudience},
		{"session cookie at /mcp", session, MCPAudience},
	}
	for _, c := range refused {
		if _, err := ParseJWT(c.token, c.audience); err == nil {
			t.Errorf("%s: accepted", c.name)
		}
	}
}

// A token listing both audiences would satisfy either verifier. None is ever
// minted that way, and one that turns up is refused.
func TestTokenWithSeveralAudiencesIsRefused(t *testing.T) {
	t.Setenv("JWT_SECRET", "test-secret-test-secret-test-secret")
	now := time.Now()
	raw, err := jwt.NewWithClaims(jwt.SigningMethodHS256, UserClaims{
		Email: "ada",
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    jwtIssuer,
			Audience:  jwt.ClaimStrings{SessionAudience, MCPAudience},
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(time.Hour)),
		},
	}).SignedString([]byte("test-secret-test-secret-test-secret"))
	if err != nil {
		t.Fatal(err)
	}
	for _, aud := range []string{SessionAudience, MCPAudience} {
		if _, err := ParseJWT(raw, aud); err == nil {
			t.Errorf("token with two audiences accepted for %s", aud)
		}
	}
}

func TestTokenWithoutExpiryIsRefused(t *testing.T) {
	t.Setenv("JWT_SECRET", "test-secret-test-secret-test-secret")
	raw, err := jwt.NewWithClaims(jwt.SigningMethodHS256, UserClaims{
		Email: "ada",
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:   jwtIssuer,
			Audience: jwt.ClaimStrings{SessionAudience},
		},
	}).SignedString([]byte("test-secret-test-secret-test-secret"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ParseJWT(raw, SessionAudience); err == nil {
		t.Error("token with no expiry accepted")
	}
}
