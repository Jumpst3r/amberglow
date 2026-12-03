package oafetch

import (
	"os"
	"testing"
)

// Unpaywall lookups are skipped without a contact address, so the tests
// that exercise them run with one.
func TestMain(m *testing.M) {
	os.Setenv("CONTACT_EMAIL", "test@example.org")
	os.Exit(m.Run())
}
