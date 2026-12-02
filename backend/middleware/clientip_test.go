package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func clientIPFor(t *testing.T, cfHeader string) string {
	t.Helper()
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "10.0.0.5:4321"
	if cfHeader != "" {
		req.Header.Set(CloudflareClientIPHeader, cfHeader)
	}
	c.Request = req
	return ClientIP(c)
}

func TestClientIPIgnoresCloudflareHeaderUnlessTrusted(t *testing.T) {
	TrustCloudflareClientIP(false)
	if got := clientIPFor(t, "198.51.100.9"); got != "10.0.0.5" {
		t.Fatalf("untrusted: got %q, want the connection address", got)
	}
}

func TestClientIPUsesCloudflareHeaderWhenTrusted(t *testing.T) {
	TrustCloudflareClientIP(true)
	t.Cleanup(func() { TrustCloudflareClientIP(false) })

	cases := []struct{ header, want string }{
		{"198.51.100.9", "198.51.100.9"},
		{" 198.51.100.9 ", "198.51.100.9"},
		{"::ffff:198.51.100.9", "198.51.100.9"},
		// IPv6 collapses to its /64.
		{"2001:db8:1:2:aaaa:bbbb:cccc:dddd", "2001:db8:1:2::/64"},
		{"2001:db8:1:2::1", "2001:db8:1:2::/64"},
		// Missing or malformed: fall back rather than key on garbage.
		{"", "10.0.0.5"},
		{"not-an-ip", "10.0.0.5"},
		{"198.51.100.9, 203.0.113.1", "10.0.0.5"},
	}
	for _, tc := range cases {
		if got := clientIPFor(t, tc.header); got != tc.want {
			t.Errorf("header %q: got %q, want %q", tc.header, got, tc.want)
		}
	}
}

// ClientAddr resolves the same way but keeps the whole address, for the
// security event log.
func TestClientAddrKeepsTheFullAddress(t *testing.T) {
	gin.SetMode(gin.TestMode)
	addrFor := func(cfHeader string) string {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.RemoteAddr = "10.0.0.5:4321"
		if cfHeader != "" {
			req.Header.Set(CloudflareClientIPHeader, cfHeader)
		}
		c.Request = req
		return ClientAddr(c)
	}

	TrustCloudflareClientIP(false)
	if got := addrFor("198.51.100.9"); got != "10.0.0.5" {
		t.Errorf("untrusted: got %q, want the connection address", got)
	}

	TrustCloudflareClientIP(true)
	t.Cleanup(func() { TrustCloudflareClientIP(false) })
	for header, want := range map[string]string{
		"2001:db8:1:2:aaaa:bbbb:cccc:dddd": "2001:db8:1:2:aaaa:bbbb:cccc:dddd",
		"::ffff:198.51.100.9":              "198.51.100.9",
		"not-an-ip":                        "10.0.0.5",
	} {
		if got := addrFor(header); got != want {
			t.Errorf("header %q: got %q, want %q", header, got, want)
		}
	}
}

func TestAnonymousLimiterKeysOnCloudflareClient(t *testing.T) {
	TrustCloudflareClientIP(true)
	t.Cleanup(func() { TrustCloudflareClientIP(false) })

	// Burst 2 halves to 1 in the in-process fallback, with no refill: each
	// distinct visitor gets exactly one request.
	r := newTestRouter(RateLimiter(Limit{Name: "test.cfip", RPS: 0, Burst: 2, Cost: 1}))
	do := func(ip string) int {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/t", nil)
		req.RemoteAddr = "10.0.0.5:4321" // same edge hop for everyone
		req.Header.Set(CloudflareClientIPHeader, ip)
		r.ServeHTTP(w, req)
		return w.Code
	}
	if code := do("198.51.100.1"); code != http.StatusOK {
		t.Fatalf("first visitor: got %d", code)
	}
	if code := do("198.51.100.2"); code != http.StatusOK {
		t.Fatalf("second visitor was throttled by the first: got %d", code)
	}
	if code := do("198.51.100.1"); code != http.StatusTooManyRequests {
		t.Fatalf("first visitor again: got %d, want 429", code)
	}
}
