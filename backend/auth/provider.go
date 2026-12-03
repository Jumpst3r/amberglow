package auth

import (
	"context"
	"time"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/middleware"
)

// ProviderIdentity is what a sign-in provider reports about the person who
// just signed in.
type ProviderIdentity struct {
	Provider string
	// Subject is the provider's immutable account id (an OIDC "sub"). Sign-in
	// resolves accounts by it, never by Login.
	Subject string
	// Login is the human-facing handle, such as a username or address.
	Login     string
	Name      string
	AvatarURL string
	// Email is a verified address when EmailVerified, else possibly empty.
	Email         string
	EmailVerified bool
	// ProviderCreatedAt is when the provider account was made, if the
	// provider says. A day-old account is worth a second look in the
	// approval queue.
	ProviderCreatedAt *time.Time
}

// Provider is one OAuth sign-in provider.
type Provider interface {
	// Name is the provider key used in routes and in user_identities.
	Name() string
	// AuthCodeURL returns the provider's consent URL for this flow.
	AuthCodeURL(state, nonce, pkceVerifier string) string
	// Exchange trades the callback's code for the person's identity.
	Exchange(ctx context.Context, code, nonce, pkceVerifier string) (*ProviderIdentity, error)
}

// providers holds the configured providers, in the order the sign-in page
// lists them.
var providers []Provider

func lookupProvider(name string) Provider {
	for _, p := range providers {
		if p.Name() == name {
			return p
		}
	}
	return nil
}

func providerNames() []string {
	out := make([]string, 0, len(providers))
	for _, p := range providers {
		out = append(out, p.Name())
	}
	return out
}

// ConfigureProviders, when a deployment sets it (from an init function),
// returns the OAuth providers to offer, in the order the sign-in page lists
// them. Without any, the app signs its single user in with a password (see
// password.go).
var ConfigureProviders func() []Provider

// Init configures the sign-in methods.
func Init() {
	providers = nil
	if ConfigureProviders != nil {
		providers = ConfigureProviders()
	}
	p, err := oidcFromEnv()
	if err != nil {
		logging.Fatalf("auth: %v", err)
	}
	if p != nil {
		providers = append(providers, p)
	}
	middleware.SingleUser = len(providers) == 0
	if len(providers) == 0 {
		initPassword()
		return
	}
	grantAdminEmails()
}

// grantAdminEmails makes the accounts whose verified address is in
// ADMIN_EMAILS admins, so the grant outlives a restart; new sign-ins are
// granted as they arrive (see grantIfAdminEmail).
func grantAdminEmails() {
	emails := adminEmails()
	if len(emails) == 0 || db.DB == nil {
		return
	}
	ids, err := db.UsersWithVerifiedEmail(emails)
	if err != nil {
		logging.Errorf("auth: looking up ADMIN_EMAILS accounts: %v", err)
		return
	}
	for _, id := range ids {
		middleware.GrantAdmin(id)
	}
}

// grantIfAdminEmail makes userID an admin when this sign-in's verified
// address is in ADMIN_EMAILS.
func grantIfAdminEmail(userID string, ident *ProviderIdentity) {
	if isAdminEmail(ident) {
		middleware.GrantAdmin(userID)
	}
}

// labeled is a provider that names its own sign-in button.
type labeled interface{ Label() string }

// AccountKeys is a Provider whose logins also serve as account keys
// (user_id), as for a deployment whose accounts predate sign-in identities.
// Providers that do not implement it get opaque account keys.
type AccountKeys interface {
	// NewAccountID is the key a new account for ident gets when no account
	// holds it yet; "" for an opaque key.
	NewAccountID(ident *ProviderIdentity) string
	// Username is what users.username holds for ident's account; "" for the
	// display name.
	Username(ident *ProviderIdentity) string
	// LegacyAccount is the key of an account from before sign-in identities
	// that ident claims at its first sign-in, or "" when there is none. The
	// claim records ident, so later sign-ins resolve by its subject.
	LegacyAccount(ident *ProviderIdentity) (userID string, err error)
}

// CallbackAliases is a Provider that also answers its OAuth callback on
// other paths under /api than /auth/<name>/callback, for app registrations
// that still point at them.
type CallbackAliases interface{ CallbackAliases() []string }

// accountKeys is the provider of ident as AccountKeys, or nil.
func accountKeys(ident *ProviderIdentity) AccountKeys {
	k, _ := lookupProvider(ident.Provider).(AccountKeys)
	return k
}

// providerLabels gives the button text of providers that choose their own.
func providerLabels() map[string]string {
	out := map[string]string{}
	for _, p := range providers {
		if l, ok := p.(labeled); ok {
			out[p.Name()] = l.Label()
		}
	}
	return out
}

// HasProviders reports whether sign-in goes through OAuth providers rather
// than the single-user password.
func HasProviders() bool { return len(providers) > 0 }
