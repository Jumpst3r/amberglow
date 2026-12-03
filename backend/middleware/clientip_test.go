package middleware

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"

	"github.com/gin-gonic/gin"
)

// testClientHeader stands in for an edge proxy's client-address header.
const testClientHeader = "X-Test-Client"

func useHeaderResolver(t *testing.T) {
	t.Helper()
	old := ClientAddrResolver
	ClientAddrResolver = func(c *gin.Context) (netip.Addr, bool) {
		addr, err := netip.ParseAddr(c.GetHeader(testClientHeader))
		return addr, err == nil
	}
	t.Cleanup(func() { ClientAddrResolver = old })
}

func clientContext(header string) *gin.Context {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "10.0.0.5:4321"
	if header != "" {
		req.Header.Set(testClientHeader, header)
	}
	c.Request = req
	return c
}

func TestClientIPWithoutResolverIsTheConnectionAddress(t *testing.T) {
	if got := ClientIP(clientContext("198.51.100.9")); got != "10.0.0.5" {
		t.Fatalf("got %q, want the connection address", got)
	}
}

func TestClientIPUsesResolver(t *testing.T) {
	useHeaderResolver(t)
	cases := []struct{ header, ip, addr string }{
		{"198.51.100.9", "198.51.100.9", "198.51.100.9"},
		{"::ffff:198.51.100.9", "198.51.100.9", "198.51.100.9"},
		// IPv6 rate-limit keys collapse to the /64; ClientAddr keeps it whole.
		{"2001:db8:1:2:aaaa:bbbb:cccc:dddd", "2001:db8:1:2::/64", "2001:db8:1:2:aaaa:bbbb:cccc:dddd"},
		// The resolver declines: fall back to the connection address.
		{"", "10.0.0.5", "10.0.0.5"},
		{"not-an-ip", "10.0.0.5", "10.0.0.5"},
	}
	for _, tc := range cases {
		c := clientContext(tc.header)
		if got := ClientIP(c); got != tc.ip {
			t.Errorf("ClientIP, header %q: got %q, want %q", tc.header, got, tc.ip)
		}
		if got := ClientAddr(c); got != tc.addr {
			t.Errorf("ClientAddr, header %q: got %q, want %q", tc.header, got, tc.addr)
		}
	}
}

func TestAnonymousLimiterKeysOnResolvedClient(t *testing.T) {
	useHeaderResolver(t)

	// Burst 2 halves to 1 in the in-process fallback, with no refill: each
	// distinct visitor gets exactly one request.
	r := newTestRouter(RateLimiter(Limit{Name: "test.resolvedip", RPS: 0, Burst: 2, Cost: 1}))
	do := func(ip string) int {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/t", nil)
		req.RemoteAddr = "10.0.0.5:4321" // same edge hop for everyone
		req.Header.Set(testClientHeader, ip)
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
