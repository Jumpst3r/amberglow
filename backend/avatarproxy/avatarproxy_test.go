package avatarproxy

import "testing"

func TestAllowedOnlyAvatarHosts(t *testing.T) {
	old := Hosts
	Hosts = []string{"avatars.example.test", "img.example.test"}
	t.Cleanup(func() { Hosts = old })

	ok := []string{
		"https://avatars.example.test/u/123?v=4",
		"https://img.example.test/a/abc=s96-c",
	}
	bad := []string{
		"http://avatars.example.test/u/123",
		"https://evil-avatars.example.test/u/1",
		"https://avatars.example.test.evil.test/u/1",
		"https://user@avatars.example.test/u/1",
		"https://avatars.example.test:8443/u/1",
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

func TestNoHostsByDefault(t *testing.T) {
	if Allowed("https://avatars.githubusercontent.com/u/1") {
		t.Error("core proxies a provider's avatars without a deployment asking")
	}
}
