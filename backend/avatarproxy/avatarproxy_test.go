package avatarproxy

import (
	"testing"

	"github.com/Jumpst3r/amberglow/backend/netegress"
)

func TestAllowedOnlyAvatarHosts(t *testing.T) {
	ok := []string{
		"https://avatars.githubusercontent.com/u/123?v=4",
		"https://lh3.googleusercontent.com/a/abc=s96-c",
	}
	bad := []string{
		"http://avatars.githubusercontent.com/u/123",
		"https://evil-avatars.githubusercontent.com/u/1",
		"https://avatars.githubusercontent.com.evil.test/u/1",
		"https://user@avatars.githubusercontent.com/u/1",
		"https://avatars.githubusercontent.com:8443/u/1",
		"https://example.com/a.png",
		"/api/avatar?src=x",
		"",
	}
	for _, u := range ok {
		if !Allowed(u) {
			t.Errorf("Allowed(%q) = false, want true", u)
		}
	}
	for _, u := range bad {
		if Allowed(u) {
			t.Errorf("Allowed(%q) = true, want false", u)
		}
	}
}

// The egress allowlist must admit every host the proxy serves, or the fetch
// is refused at dial time.
func TestHostsAreEgressAllowed(t *testing.T) {
	for _, h := range Hosts {
		if !netegress.Allowed(h) {
			t.Errorf("netegress does not allow %s", h)
		}
	}
}
