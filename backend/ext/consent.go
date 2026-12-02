package ext

import "time"

// ConsentGate holds accounts back until they accept the deployment's legal
// documents. With none set (the default) nothing is gated.
type ConsentGate interface {
	// Outstanding reports whether the account must accept before it may use
	// the app. Callers fail closed: an error denies access.
	Outstanding(userID string) (bool, error)
	// MeFields returns what the app needs to show the consent screen, merged
	// into the /api/auth/me response.
	MeFields(userID string) map[string]any
	// Status is the admin's view, read fresh: whether the account still has
	// to accept, and when it last accepted the Terms (nil if never). An admin
	// approves an account only once nothing is outstanding.
	Status(userID string) (outstanding bool, acceptedAt *time.Time, err error)
}

// Consent is the deployment's consent gate; nil means none.
var Consent ConsentGate
