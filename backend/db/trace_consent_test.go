package db

import (
	"testing"

	"github.com/lib/pq"
)

// The rule this enforces is that consent is affirmative and unanimous: every
// account whose data a trace would carry has to have said yes, and anything
// else — a silent account, an unknown one, a failed lookup — is a no.
func TestTraceContentConsentRequiresEveryParty(t *testing.T) {
	requireTestDB(t)

	const (
		optedIn    = "trace-consent-yes@example.com"
		optedInToo = "trace-consent-yes-2@example.com"
		silent     = "trace-consent-silent@example.com"
		withdrawn  = "trace-consent-no@example.com"
	)
	t.Cleanup(func() {
		DB.Exec(`DELETE FROM user_preferences WHERE user_id = ANY($1)`,
			pq.Array([]string{optedIn, optedInToo, silent, withdrawn}))
	})

	for _, email := range []string{optedIn, optedInToo} {
		if err := SetTraceContentConsent(email, true); err != nil {
			t.Fatalf("recording consent for %s: %v", email, err)
		}
	}
	if err := SetTraceContentConsent(withdrawn, false); err != nil {
		t.Fatalf("recording withdrawal: %v", err)
	}

	cases := []struct {
		name    string
		parties []string
		want    bool
	}{
		{"one account that opted in", []string{optedIn}, true},
		{"both accounts opted in", []string{optedIn, optedInToo}, true},
		{"the same account named twice", []string{optedIn, optedIn}, true},
		{"one of them never answered", []string{optedIn, silent}, false},
		{"one of them said no", []string{optedIn, withdrawn}, false},
		{"only a silent account", []string{silent}, false},
		{"an account that does not exist", []string{"nobody@example.com"}, false},
		{"an empty party", []string{optedIn, ""}, false},
		{"nobody at all", nil, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := TraceContentConsent(tc.parties...); got != tc.want {
				t.Fatalf("TraceContentConsent(%q) = %v, want %v", tc.parties, got, tc.want)
			}
		})
	}
}

// Consent survives a round trip and can be withdrawn again.
func TestTraceContentConsentRoundTrip(t *testing.T) {
	requireTestDB(t)

	const email = "trace-consent-roundtrip@example.com"
	t.Cleanup(func() { DB.Exec(`DELETE FROM user_preferences WHERE user_id = $1`, email) })

	// An account that has never been asked has not agreed.
	got, err := GetTraceContentConsent(email)
	if err != nil {
		t.Fatalf("reading an unset preference: %v", err)
	}
	if got {
		t.Fatal("an account with no stored preference must not count as consenting")
	}

	for _, want := range []bool{true, false, true} {
		if err := SetTraceContentConsent(email, want); err != nil {
			t.Fatalf("setting consent to %v: %v", want, err)
		}
		got, err := GetTraceContentConsent(email)
		if err != nil {
			t.Fatalf("reading back consent: %v", err)
		}
		if got != want {
			t.Fatalf("stored consent = %v, want %v", got, want)
		}
	}
}
