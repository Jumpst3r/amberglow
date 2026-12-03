package auth

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/golang-jwt/jwt/v5"
)

// fakeIssuer is a minimal OpenID Connect provider: discovery, keys, and a
// token endpoint that answers with whatever ID token claims the test sets.
type fakeIssuer struct {
	srv    *httptest.Server
	key    *rsa.PrivateKey
	claims jwt.MapClaims
}

func newFakeIssuer(t *testing.T) *fakeIssuer {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeIssuer{key: key}
	mux := http.NewServeMux()
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer":                                f.srv.URL,
			"authorization_endpoint":                f.srv.URL + "/authorize",
			"token_endpoint":                        f.srv.URL + "/token",
			"jwks_uri":                              f.srv.URL + "/jwks",
			"id_token_signing_alg_values_supported": []string{"RS256"},
		})
	})
	mux.HandleFunc("/jwks", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &key.PublicKey, KeyID: "k1", Algorithm: "RS256", Use: "sig"}}})
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		tok := jwt.NewWithClaims(jwt.SigningMethodRS256, f.claims)
		tok.Header["kid"] = "k1"
		signed, err := tok.SignedString(key)
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "at", "token_type": "Bearer", "id_token": signed})
	})
	return f
}

func (f *fakeIssuer) baseClaims() jwt.MapClaims {
	now := time.Now()
	return jwt.MapClaims{
		"iss": f.srv.URL, "aud": "amberglow", "sub": "user-42",
		"email": "Ada@Lab.example", "email_verified": true,
		"name": "Ada Lovelace", "preferred_username": "ada",
		"nonce": "n-1", "iat": now.Unix(), "exp": now.Add(time.Hour).Unix(),
	}
}

func oidcEnv(t *testing.T, issuer string) {
	t.Setenv("OIDC_ISSUER", issuer)
	t.Setenv("OIDC_CLIENT_ID", "amberglow")
	t.Setenv("OIDC_CLIENT_SECRET", "secret")
	t.Setenv("OIDC_REDIRECT_URL", "https://app.test/api/auth/oidc/callback")
}

func TestOIDCSignIn(t *testing.T) {
	f := newFakeIssuer(t)
	oidcEnv(t, f.srv.URL)
	t.Setenv("OIDC_NAME", "Lab login")
	p, err := oidcFromEnv()
	if err != nil || p == nil {
		t.Fatalf("oidcFromEnv: %v", err)
	}
	if p.Name() != "oidc" || p.Label() != "Lab login" {
		t.Errorf("name/label = %q/%q", p.Name(), p.Label())
	}

	f.claims = f.baseClaims()
	ident, err := p.Exchange(context.Background(), "code", "n-1", "verifier")
	if err != nil {
		t.Fatal(err)
	}
	if ident.Subject != "user-42" || ident.Login != "ada" || ident.Name != "Ada Lovelace" ||
		!ident.EmailVerified || ident.Email != "ada@lab.example" {
		t.Errorf("identity = %+v", ident)
	}

	// A token minted for another sign-in (nonce) is refused.
	if _, err := p.Exchange(context.Background(), "code", "other-nonce", "verifier"); err == nil {
		t.Error("nonce mismatch accepted")
	}

	// An unverified address is not used.
	f.claims = f.baseClaims()
	f.claims["email_verified"] = false
	ident, err = p.Exchange(context.Background(), "code", "n-1", "verifier")
	if err != nil {
		t.Fatal(err)
	}
	if ident.EmailVerified || ident.Email != "" {
		t.Errorf("unverified address used: %+v", ident)
	}

	// Signed by someone else: refused.
	other, _ := rsa.GenerateKey(rand.Reader, 2048)
	f.key, other = other, f.key
	f.claims = f.baseClaims()
	signedByOther := jwt.NewWithClaims(jwt.SigningMethodRS256, f.claims)
	signedByOther.Header["kid"] = "k1"
	raw, _ := signedByOther.SignedString(f.key)
	if _, err := p.identityFromIDToken(context.Background(), raw, "n-1"); err == nil {
		t.Error("token signed with an unknown key accepted")
	}
	f.key = other
}

func TestOIDCNeedsClientAndRedirect(t *testing.T) {
	t.Setenv("OIDC_ISSUER", "https://idp.example")
	t.Setenv("OIDC_CLIENT_ID", "")
	if _, err := oidcFromEnv(); err == nil {
		t.Error("missing client id accepted")
	}
	t.Setenv("OIDC_ISSUER", "")
	if p, err := oidcFromEnv(); p != nil || err != nil {
		t.Errorf("unset issuer = %v, %v; want nothing", p, err)
	}
}

func TestAdminEmailNeedsVerifiedAddress(t *testing.T) {
	t.Setenv("ADMIN_EMAILS", " Ada@Lab.example ,other@x.example")
	if !isAdminEmail(&ProviderIdentity{Email: "ada@lab.example", EmailVerified: true}) {
		t.Error("listed verified address not an admin")
	}
	if isAdminEmail(&ProviderIdentity{Email: "ada@lab.example", EmailVerified: false}) {
		t.Error("unverified address made an admin")
	}
	if isAdminEmail(&ProviderIdentity{Email: "eve@lab.example", EmailVerified: true}) {
		t.Error("unlisted address made an admin")
	}
}
