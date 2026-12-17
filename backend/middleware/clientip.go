package middleware

import (
	"net/netip"

	"github.com/gin-gonic/gin"
)

// ClientAddrResolver, when set, reports the visitor's address for a request,
// for a deployment whose edge proxy carries it in a header of its own. ok
// false falls back to gin's ClientIP (the connection address, or
// X-Forwarded-For from a trusted proxy; see TRUSTED_PROXIES). A deployment
// sets it from an init function, and must only report an address the edge
// proxy itself set, never one a client could send.
var ClientAddrResolver func(*gin.Context) (addr netip.Addr, ok bool)

// ClientIP returns the address anonymous callers are rate limited by. IPv6
// addresses are reduced to their /64, the smallest block an ISP routinely
// assigns one subscriber, so a single visitor cannot step through addresses
// in their own prefix to get a fresh bucket each time. That holds whether the
// address comes from ClientAddrResolver or from gin.
func ClientIP(c *gin.Context) string {
	if addr, ok := resolvedClientAddr(c); ok {
		return rateLimitPrefix(addr)
	}
	ip := c.ClientIP()
	if addr, err := netip.ParseAddr(ip); err == nil {
		return rateLimitPrefix(addr.Unmap())
	}
	return ip
}

// ClientAddr is the visitor's full address, resolved as ClientIP resolves it
// but never reduced to a prefix. It is for records that must name the exact
// address (the security event log), not for rate-limit keys.
func ClientAddr(c *gin.Context) string {
	if addr, ok := resolvedClientAddr(c); ok {
		return addr.String()
	}
	return c.ClientIP()
}

func resolvedClientAddr(c *gin.Context) (netip.Addr, bool) {
	if ClientAddrResolver == nil {
		return netip.Addr{}, false
	}
	addr, ok := ClientAddrResolver(c)
	if !ok || !addr.IsValid() {
		return netip.Addr{}, false
	}
	return addr.Unmap(), true
}

func rateLimitPrefix(addr netip.Addr) string {
	if addr.Is6() {
		if p, err := addr.Prefix(64); err == nil {
			return p.String()
		}
	}
	return addr.String()
}

// PublicHostResolver, when set, reports the host the visitor's browser
// addressed, for a deployment whose edge proxy reaches the API under another
// host and carries the original in a header of its own. ok false falls back
// to the request's Host. A deployment sets it from an init function, and
// must only report a host its own proxy set, never one a client could send.
var PublicHostResolver func(*gin.Context) (host string, ok bool)

// PublicHost is the host the visitor's browser addressed: PublicHostResolver's
// answer, else the request's Host header.
func PublicHost(c *gin.Context) string {
	if PublicHostResolver != nil {
		if h, ok := PublicHostResolver(c); ok && h != "" {
			return h
		}
	}
	return c.Request.Host
}
