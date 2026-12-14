package middleware

import "testing"

func TestOriginAllowed(t *testing.T) {
	allowed := []string{"http://localhost:80", " http://127.0.0.1:8080 ", "https://lib.example.org:443"}
	cases := []struct {
		origin string
		want   bool
	}{
		{"http://localhost", true},
		{"http://localhost:80", true},
		{"HTTP://LOCALHOST", true},
		{"http://127.0.0.1:8080", true},
		{"http://127.0.0.1", false},
		{"https://localhost", false},
		{"https://lib.example.org", true},
		{"http://lib.example.org", false},
		{"http://localhost.evil.example", false},
		{"null", false},
		{"", false},
	}
	for _, c := range cases {
		if got := OriginAllowed(c.origin, allowed); got != c.want {
			t.Errorf("OriginAllowed(%q) = %v, want %v", c.origin, got, c.want)
		}
	}
}

func TestOriginAllowedIPv6(t *testing.T) {
	if !OriginAllowed("http://[::1]", []string{"http://[::1]:80"}) {
		t.Error("[::1] with and without :80 should match")
	}
}

func TestAllowedOrigins(t *testing.T) {
	t.Setenv("CORS_ORIGINS", "")
	if got := AllowedOrigins(); len(got) != 1 || got[0] != DefaultCORSOrigins {
		t.Errorf("unset: %v", got)
	}
	t.Setenv("CORS_ORIGINS", "http://a, ,http://b")
	if got := AllowedOrigins(); len(got) != 2 || got[0] != "http://a" || got[1] != "http://b" {
		t.Errorf("list: %v", got)
	}
}
