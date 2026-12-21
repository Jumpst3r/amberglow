package auth

import (
	"testing"
)

func TestDisplayNameNeverAnEmail(t *testing.T) {
	cases := []struct {
		ident ProviderIdentity
		want  string
	}{
		{ProviderIdentity{Provider: "google", Login: "jane@example.com", Name: "Jane Doe"}, "Jane Doe"},
		{ProviderIdentity{Provider: "google", Login: "jane@example.com", Name: "jane@example.com"}, "jane"},
		{ProviderIdentity{Provider: "google", Login: "jane@example.com"}, "jane"},
		{ProviderIdentity{Provider: "github", Login: "octocat", Name: ""}, "octocat"},
	}
	for _, tc := range cases {
		if got := displayName(&tc.ident); got != tc.want {
			t.Errorf("displayName(%+v) = %q, want %q", tc.ident, got, tc.want)
		}
	}
}

func TestSafeRedirectPath(t *testing.T) {
	for in, want := range map[string]string{
		"/library":         "/library",
		"//evil.com":       "",
		"https://evil.com": "",
		"/\\evil.com":      "",
		"library":          "",
		"/\t/evil.com":     "",
		"/\n/evil.com":     "",
		"/\r/evil.com":     "",
		"/\x7f/evil.com":   "",
		"/library?q=a%20b": "/library?q=a%20b",
		"/doc/1#page=2":    "/doc/1#page=2",
	} {
		if got := safeRedirectPath(in); got != want {
			t.Errorf("safeRedirectPath(%q) = %q, want %q", in, got, want)
		}
	}
}
