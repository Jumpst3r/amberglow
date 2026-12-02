package auth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
)

// A generic OpenID Connect provider turns an install multi-user: Keycloak,
// Authentik, Google, a university's identity provider — anything that speaks
// OIDC. Configured with
//
//	OIDC_ISSUER         the issuer URL (discovery is read from it)
//	OIDC_CLIENT_ID      the client registered with the provider
//	OIDC_CLIENT_SECRET
//	OIDC_REDIRECT_URL   this app's callback: https://<host>/api/auth/oidc/callback
//	OIDC_NAME           the sign-in button's label (default "Single sign-on")

// oidcHTTPClient talks to the identity provider. Not the egress-guarded
// client: the issuer is the operator's own configuration rather than anything
// a user supplied, and a self-hosted provider usually lives on a private
// address the guard refuses.
var oidcHTTPClient = &http.Client{Timeout: 30 * time.Second}

type oidcProvider struct {
	cfg      oauth2.Config
	verifier *oidc.IDTokenVerifier
	label    string
}

// oidcFromEnv returns the configured OIDC provider, or nil when OIDC_ISSUER
// is unset. Discovery is retried for a minute, so a provider started beside
// the app in the same compose file has time to come up.
func oidcFromEnv() (*oidcProvider, error) {
	issuer := strings.TrimSpace(os.Getenv("OIDC_ISSUER"))
	if issuer == "" {
		return nil, nil
	}
	clientID := os.Getenv("OIDC_CLIENT_ID")
	redirect := os.Getenv("OIDC_REDIRECT_URL")
	if clientID == "" || redirect == "" {
		return nil, errors.New("OIDC_ISSUER is set: OIDC_CLIENT_ID and OIDC_REDIRECT_URL are required too")
	}
	ctx := oidc.ClientContext(context.Background(), oidcHTTPClient)
	var discovered *oidc.Provider
	var err error
	for attempt := 0; attempt < 12; attempt++ {
		if discovered, err = oidc.NewProvider(ctx, issuer); err == nil {
			break
		}
		logging.Warnf("auth: OIDC discovery at %s: %v (retrying)", issuer, err)
		time.Sleep(5 * time.Second)
	}
	if err != nil {
		return nil, fmt.Errorf("OIDC discovery at %s: %w", issuer, err)
	}
	label := strings.TrimSpace(os.Getenv("OIDC_NAME"))
	if label == "" {
		label = "Single sign-on"
	}
	return &oidcProvider{
		cfg: oauth2.Config{
			ClientID:     clientID,
			ClientSecret: os.Getenv("OIDC_CLIENT_SECRET"),
			RedirectURL:  redirect,
			Endpoint:     discovered.Endpoint(),
			Scopes:       []string{oidc.ScopeOpenID, "email", "profile"},
		},
		verifier: discovered.Verifier(&oidc.Config{ClientID: clientID}),
		label:    label,
	}, nil
}

func (p *oidcProvider) Name() string { return db.ProviderOIDC }

// Label is the sign-in button's text.
func (p *oidcProvider) Label() string { return p.label }

func (p *oidcProvider) AuthCodeURL(state, nonce, pkceVerifier string) string {
	return p.cfg.AuthCodeURL(state, oidc.Nonce(nonce), oauth2.S256ChallengeOption(pkceVerifier))
}

type oidcClaims struct {
	Email             string `json:"email"`
	EmailVerified     bool   `json:"email_verified"`
	Name              string `json:"name"`
	PreferredUsername string `json:"preferred_username"`
	Picture           string `json:"picture"`
}

func (p *oidcProvider) Exchange(ctx context.Context, code, nonce, pkceVerifier string) (*ProviderIdentity, error) {
	ctx = oidc.ClientContext(ctx, oidcHTTPClient)
	tok, err := p.cfg.Exchange(context.WithValue(ctx, oauth2.HTTPClient, oidcHTTPClient), code, oauth2.VerifierOption(pkceVerifier))
	if err != nil {
		return nil, fmt.Errorf("oidc token exchange: %w", err)
	}
	rawID, _ := tok.Extra("id_token").(string)
	if rawID == "" {
		return nil, errors.New("oidc token response carried no id_token")
	}
	return p.identityFromIDToken(ctx, rawID, nonce)
}

// identityFromIDToken verifies the ID token (signature, issuer, audience,
// expiry, nonce) and reads the identity from its claims.
func (p *oidcProvider) identityFromIDToken(ctx context.Context, rawID, nonce string) (*ProviderIdentity, error) {
	idTok, err := p.verifier.Verify(oidc.ClientContext(ctx, oidcHTTPClient), rawID)
	if err != nil {
		return nil, fmt.Errorf("oidc id_token: %w", err)
	}
	if nonce == "" || idTok.Nonce != nonce {
		return nil, errors.New("oidc id_token: nonce mismatch")
	}
	if idTok.Subject == "" {
		return nil, errors.New("provider returned no account id")
	}
	var c oidcClaims
	if err := idTok.Claims(&c); err != nil {
		return nil, fmt.Errorf("oidc id_token claims: %w", err)
	}
	login := c.PreferredUsername
	if login == "" {
		login = db.NormalizeEmail(c.Email)
	}
	ident := &ProviderIdentity{
		Provider:  db.ProviderOIDC,
		Subject:   idTok.Subject,
		Login:     login,
		Name:      c.Name,
		AvatarURL: c.Picture,
	}
	if c.EmailVerified && c.Email != "" {
		ident.Email = db.NormalizeEmail(c.Email)
		ident.EmailVerified = true
	}
	if ident.Name == "" {
		ident.Name = ident.Login
	}
	return ident, nil
}

// adminEmails is ADMIN_EMAILS: verified addresses whose accounts are admins.
func adminEmails() []string {
	var out []string
	for _, e := range strings.Split(os.Getenv("ADMIN_EMAILS"), ",") {
		if e = db.NormalizeEmail(strings.TrimSpace(e)); e != "" {
			out = append(out, e)
		}
	}
	return out
}

// isAdminEmail reports whether a sign-in's verified address is listed in
// ADMIN_EMAILS. An unverified address never counts: anyone can type one.
func isAdminEmail(ident *ProviderIdentity) bool {
	if ident == nil || !ident.EmailVerified || ident.Email == "" {
		return false
	}
	for _, e := range adminEmails() {
		if e == ident.Email {
			return true
		}
	}
	return false
}
