// Package netegress is the allowlist for outbound HTTP from the backend.
//
// The ingestion tier parses untrusted uploads and holds the Postgres, blob,
// Qdrant and model credentials, and it has real internet access because
// reference import fetches open-access PDFs. That combination is what makes
// egress worth constraining: an attacker who wins a parser, or who merely
// steers a URL the importer follows, otherwise has an open socket to anywhere
// for exfiltration. Everything this backend legitimately talks to is a short,
// static list of research APIs and preprint servers plus the model endpoints
// named in configuration, so an allowlist costs nothing to maintain and turns
// "reach anything" into "reach a short list of known hosts".
//
// Two checks, at two different layers:
//
//   - Host allowlist, enforced in DialContext. Doing it at dial time rather
//     than before the request means redirect chains are covered by the same
//     check — a 302 to an internal service never gets a socket.
//
//   - Resolved-address guard, also at dial time, rejecting loopback, private,
//     link-local and unspecified addresses, then dialing the address that was
//     just validated. Without that last step a hostile DNS server can answer
//     twice and send the second answer somewhere else (DNS rebinding).
//
// This does not replace network-level egress control. A compromised parser
// that opens its own socket never goes through Go's HTTP stack, so the
// container still belongs behind an egress proxy or NSG in production. What
// this package covers is every request the application itself makes.
package netegress

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

// staticHosts are the hosts this backend is built to talk to. Exact matches
// only: no suffix matching, because "ends with arxiv.org" also matches
// "evil-arxiv.org" for anyone who has read a CVE.
var staticHosts = []string{
	// Bibliographic metadata APIs.
	"api.crossref.org",
	"api.openalex.org",
	"api.opencitations.net",
	"api.unpaywall.org",
	// bioRxiv/medRxiv's API, the record of a preprint's licence (oafetch).
	"api.biorxiv.org",
	// arXiv's OAI-PMH service, the record of an arXiv paper's licence (oafetch).
	"oaipmh.arxiv.org",
	// OAuth identity.
	"api.github.com",
	"github.com",
	"accounts.google.com",
	"oauth2.googleapis.com",
	"www.googleapis.com", // Google's ID-token signing keys (JWKS)
	// Profile pictures, fetched by avatarproxy so browsers never are.
	"avatars.githubusercontent.com",
	"lh3.googleusercontent.com",
}

// PDFSourceHosts are the open-access hosts papers are downloaded from, by
// one-click import and the batch importers (see oafetch). Each serves papers
// as plain PDFs over a public URL; the resolved-IP check in DialContext still
// applies to every one of them. Kept to the preprint servers on purpose: the
// server only downloads a paper a user asked for, from a host whose terms
// allow it.
var PDFSourceHosts = []string{
	"arxiv.org", "www.arxiv.org", "export.arxiv.org",
	"biorxiv.org", "www.biorxiv.org",
	"medrxiv.org", "www.medrxiv.org",
}

// endpointEnv names the configuration variables whose host is, by definition,
// a host we are meant to reach. Reading them here means a deployment that
// moves its Azure OpenAI resource does not also have to remember to edit an
// allowlist — the endpoint it already configured is the allowlist entry.
var endpointEnv = []string{
	"AZURE_OPENAI_ENDPOINT",
	"AZURE_COHERE_ENDPOINT",
	"ACS_ENDPOINT",
	"LANGSMITH_ENDPOINT",
	"OTEL_EXPORTER_OTLP_ENDPOINT",
}

var (
	allowedOnce sync.Once
	allowed     map[string]bool
)

func allowset() map[string]bool {
	allowedOnce.Do(func() {
		allowed = make(map[string]bool, len(staticHosts)+len(PDFSourceHosts)+8)
		for _, h := range staticHosts {
			allowed[h] = true
		}
		for _, h := range PDFSourceHosts {
			allowed[h] = true
		}
		for _, key := range endpointEnv {
			if h := hostOf(os.Getenv(key)); h != "" {
				allowed[h] = true
			}
		}
		// The ACS connection string (key auth for email outside Azure)
		// carries its endpoint as "endpoint=https://...;accesskey=...".
		for _, part := range strings.Split(os.Getenv("ACS_CONNECTION_STRING"), ";") {
			if k, v, ok := strings.Cut(strings.TrimSpace(part), "="); ok && strings.EqualFold(k, "endpoint") {
				if h := hostOf(v); h != "" {
					allowed[h] = true
				}
			}
		}
		// EGRESS_ALLOWED_HOSTS is the deployment-side escape hatch: a
		// comma-separated list of extra hostnames, so an operator adding a
		// mirror or a new metadata source does not need a code change.
		for _, h := range strings.Split(os.Getenv("EGRESS_ALLOWED_HOSTS"), ",") {
			h = strings.ToLower(strings.TrimSpace(h))
			if h != "" {
				allowed[h] = true
			}
		}
	})
	return allowed
}

// hostOf pulls the hostname out of a configured endpoint URL, tolerating a
// bare "host" or "host:port" for the variables that are sometimes written
// that way.
func hostOf(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Hostname())
}

// Allowed reports whether host may be contacted. host may carry a port.
func Allowed(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "" {
		return false
	}
	if stripped, _, err := net.SplitHostPort(h); err == nil {
		h = stripped
	}
	return allowset()[h]
}

// AllowedHosts returns the effective allowlist, for startup logging and for
// the admin diagnostics endpoint.
func AllowedHosts() []string {
	set := allowset()
	out := make([]string, 0, len(set))
	for h := range set {
		out = append(out, h)
	}
	return out
}

// ErrBlocked is returned when a request targets a host outside the allowlist.
// Callers that surface errors to users should not echo it verbatim; it names
// internal configuration.
type ErrBlocked struct{ Host string }

func (e *ErrBlocked) Error() string {
	return fmt.Sprintf("egress to %q is not on the allowlist", e.Host)
}

// isDisallowedIP reports addresses that should never be the target of an
// outbound request from this server: loopback, RFC1918, link-local (which
// includes the 169.254.169.254 cloud metadata endpoint), and unspecified.
func isDisallowedIP(ip net.IP) bool {
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() || ip.IsUnspecified()
}

// DialContext is the guarded dialer: allowlist, then resolve, then validate
// every returned address, then connect to the one that was validated.
func DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	if !Allowed(host) {
		return nil, &ErrBlocked{Host: host}
	}
	ips, err := net.DefaultResolver.LookupHost(ctx, host)
	if err != nil {
		return nil, fmt.Errorf("resolve %q: %w", host, err)
	}
	for _, ipStr := range ips {
		if ip := net.ParseIP(ipStr); ip != nil && isDisallowedIP(ip) {
			return nil, fmt.Errorf("%s resolves to disallowed address %s", host, ipStr)
		}
	}
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	// Dial the validated literal, not the name, so no second resolution can
	// return a different answer than the one just checked.
	return dialer.DialContext(ctx, network, net.JoinHostPort(ips[0], port))
}

// Transport returns an http.Transport whose dials are allowlisted. base may be
// nil, in which case a clone of http.DefaultTransport's settings is used.
func Transport(base *http.Transport) *http.Transport {
	if base == nil {
		base, _ = http.DefaultTransport.(*http.Transport)
	}
	t := base.Clone()
	t.DialContext = DialContext
	return t
}

// RoundTripper is Transport as an http.RoundTripper, for composing with
// wrappers such as reqmetrics.Transport.
func RoundTripper() http.RoundTripper { return Transport(nil) }

// CheckRedirect rejects a redirect chain that leaves the allowlist. The dialer
// would refuse the connection anyway; failing here as well produces a clear
// error instead of a dial failure, and stops the request before a new
// connection is attempted.
func CheckRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return fmt.Errorf("too many redirects")
	}
	if !Allowed(req.URL.Host) {
		return &ErrBlocked{Host: req.URL.Host}
	}
	return nil
}

// Client returns an HTTP client with the allowlisted transport and redirect
// policy. Use it for every outbound call that carries or follows data the
// user influenced.
func Client(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout:       timeout,
		Transport:     Transport(nil),
		CheckRedirect: CheckRedirect,
	}
}
