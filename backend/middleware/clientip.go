package middleware

import (
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/logging"
)

// Client address for anonymous rate limiting.
//
// Behind Cloudflare, a Pages Function and the Container Apps ingress, the
// address gin resolves from the connection and X-Forwarded-For is a Cloudflare
// edge or an ingress proxy, never the visitor, so every anonymous caller used
// to share one bucket per limiter. Cloudflare puts the visitor's address in
// CF-Connecting-IP and overwrites any value a client sends.
//
// That header is only trustworthy if Cloudflare is the only thing that can
// reach the origin, and only for our zone: a request through someone else's
// Cloudflare account or Worker could otherwise carry a value of their choosing.
// Authenticated Origin Pulls in enforce mode (origin_auth.go) is what
// guarantees both, so the header is honoured only in that mode; see
// TrustCloudflareClientIP. In any other mode this falls back to gin's
// ClientIP, which is right for local development and the self-hosted VM.

// CloudflareClientIPHeader carries the visitor's address, set by Cloudflare's
// edge.
const CloudflareClientIPHeader = "CF-Connecting-IP"

// cloudflareWorkerEgress is the address Cloudflare puts in CF-Connecting-IP
// for a Worker subrequest that crosses zones. Seeing it means the hop in front
// of us (the Pages Function) is not passing the visitor's address on, and all
// its callers share one bucket again.
var cloudflareWorkerEgress = netip.MustParseAddr("2a06:98c0:3600::103")

var (
	trustCloudflareIP atomic.Bool
	warnWorkerEgress  sync.Once
)

// TrustCloudflareClientIP decides whether ClientIP reads CF-Connecting-IP.
// Call it once at startup with whether origin authentication is enforced.
func TrustCloudflareClientIP(trust bool) {
	trustCloudflareIP.Store(trust)
}

// ClientIP returns the address anonymous callers are rate limited by. IPv6
// addresses are reduced to their /64, the smallest block an ISP routinely
// assigns one subscriber, so a single visitor cannot step through addresses
// in their own prefix to get a fresh bucket each time.
func ClientIP(c *gin.Context) string {
	if addr, ok := cloudflareClientAddr(c); ok {
		return rateLimitPrefix(addr)
	}
	return c.ClientIP()
}

// ClientAddr is the visitor's full address, resolved as ClientIP resolves it
// but never reduced to a prefix. It is for records that must name the exact
// address (the security event log), not for rate-limit keys.
func ClientAddr(c *gin.Context) string {
	if addr, ok := cloudflareClientAddr(c); ok {
		return addr.String()
	}
	return c.ClientIP()
}

// cloudflareClientAddr is CF-Connecting-IP when it is trusted and parses.
func cloudflareClientAddr(c *gin.Context) (netip.Addr, bool) {
	if !trustCloudflareIP.Load() {
		return netip.Addr{}, false
	}
	raw := strings.TrimSpace(c.GetHeader(CloudflareClientIPHeader))
	if raw == "" {
		return netip.Addr{}, false
	}
	addr, err := netip.ParseAddr(raw)
	if err != nil {
		return netip.Addr{}, false
	}
	addr = addr.Unmap()
	if addr == cloudflareWorkerEgress {
		warnWorkerEgress.Do(func() {
			logging.Warnf("client IP: %s is %s (Cloudflare Worker egress): a Worker in front of the API is not forwarding the visitor's address, so its callers share one anonymous rate-limit bucket", CloudflareClientIPHeader, raw)
		})
	}
	return addr, true
}

func rateLimitPrefix(addr netip.Addr) string {
	if addr.Is6() {
		if p, err := addr.Prefix(64); err == nil {
			return p.String()
		}
	}
	return addr.String()
}
