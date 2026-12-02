package auth

import (
	"context"
	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/middleware"
	"time"
)

// ProviderIdentity is what a sign-in provider reports about the person who
// just signed in.
type ProviderIdentity struct {
	Provider string
	// Subject is the provider's immutable account id: GitHub's numeric id,
	// Google's "sub". Sign-in resolves accounts by it, never by Login.
	Subject string
	// Login is the human-facing handle: the GitHub login, the Google address.
	Login     string
	Name      string
	AvatarURL string
	// Email is a verified address when EmailVerified, else possibly empty.
	Email         string
	EmailVerified bool
	// ProviderCreatedAt is when the provider account was made, when the
	// provider says (GitHub does). A day-old account is worth a second look
	// in the approval queue.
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
// lists them. A provider without a client id is left out, so a deployment
// that never set up Google keeps working with GitHub alone.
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
