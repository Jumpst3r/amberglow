package middleware

import (
	"net/url"
	"os"
	"strings"
)

// DefaultCORSOrigins is the allow-list when CORS_ORIGINS is unset: the Vite
// dev server.
const DefaultCORSOrigins = "http://localhost:5173"

// AllowedOrigins reads CORS_ORIGINS (comma-separated), DefaultCORSOrigins
// when it is unset.
func AllowedOrigins() []string {
	v := os.Getenv("CORS_ORIGINS")
	if strings.TrimSpace(v) == "" {
		v = DefaultCORSOrigins
	}
	var out []string
	for _, o := range strings.Split(v, ",") {
		if o = strings.TrimSpace(o); o != "" {
			out = append(out, o)
		}
	}
	return out
}

// OriginAllowed reports whether a browser's Origin header names one of the
// allowed origins. A browser leaves the scheme's default port out of Origin
// (http://localhost, never http://localhost:80), so an allowed origin that
// spells it out, as docker-compose.yml's default does for AMBERGLOW_PORT=80,
// still matches.
func OriginAllowed(origin string, allowed []string) bool {
	o := canonicalOrigin(origin)
	if o == "" {
		return false
	}
	for _, a := range allowed {
		if canonicalOrigin(a) == o {
			return true
		}
	}
	return false
}

// canonicalOrigin lower-cases scheme and host and drops a default port; ""
// for anything that is not a scheme://host[:port] origin.
func canonicalOrigin(s string) string {
	u, err := url.Parse(strings.TrimSpace(s))
	if err != nil || u.Scheme == "" || u.Host == "" || u.User != nil ||
		(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return ""
	}
	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	if (scheme == "http" && port == "80") || (scheme == "https" && port == "443") {
		port = ""
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if port != "" {
		return scheme + "://" + host + ":" + port
	}
	return scheme + "://" + host
}
