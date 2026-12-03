// Package netegress is the allowlist for outbound HTTP from the backend.
//
// The backend parses untrusted uploads, holds database, storage and model
// credentials, and fetches open-access PDFs from the internet. An attacker who
// wins a parser, or steers a URL the importer follows, would otherwise have an
// open socket to anywhere. Everything the backend legitimately talks to is a
// short list of research APIs and preprint servers plus configured endpoints.
//
// Both checks run at dial time, so redirect chains are covered too:
//
//   - the host must be on the allowlist;
//   - every resolved address must not be loopback, private, link-local or
//     unspecified, and the validated address is what gets dialed, so a
//     hostile DNS server cannot answer differently the second time (DNS
//     rebinding).
//
// This does not replace network-level egress control: code that opens its own
// socket never goes through Go's HTTP stack. It covers every request the
// application itself makes.
//
// A process with no route out sets EGRESS_PROXY, and its requests go through
// that proxy instead (see Transport).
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
// only: suffix matching would let "evil-arxiv.org" pass as "arxiv.org".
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
}

// PDFSourceHosts are the open-access hosts papers are downloaded from by
// one-click import and the batch importers (see oafetch). Kept to preprint
// servers on purpose: the server only downloads a paper a user asked for, from
// a host whose terms allow it.
var PDFSourceHosts = []string{
	"arxiv.org", "www.arxiv.org", "export.arxiv.org",
	"biorxiv.org", "www.biorxiv.org",
	"medrxiv.org", "www.medrxiv.org",
}

// endpointEnv names configuration variables whose host is, by definition, one
// the backend is meant to reach, so a configured endpoint needs no separate
// allowlist entry.
var endpointEnv = []string{
	"LANGSMITH_ENDPOINT",
	"OTEL_EXPORTER_OTLP_ENDPOINT",
}

// ExtraHosts, when a deployment sets it (from an init function), returns more
// hosts to allow: those of the services only its own code calls. It is read
// once, with the rest of the allowlist.
var ExtraHosts func() []string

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
			if h := HostOf(os.Getenv(key)); h != "" {
				allowed[h] = true
			}
		}
		if ExtraHosts != nil {
			for _, h := range ExtraHosts() {
				if h = strings.ToLower(strings.TrimSpace(h)); h != "" {
					allowed[h] = true
				}
			}
		}
		// EGRESS_ALLOWED_HOSTS: comma-separated extra hostnames, so an
		// operator can add a mirror or source without a code change.
		for _, h := range strings.Split(os.Getenv("EGRESS_ALLOWED_HOSTS"), ",") {
			h = strings.ToLower(strings.TrimSpace(h))
			if h != "" {
				allowed[h] = true
			}
		}
	})
	return allowed
}

// HostOf pulls the hostname out of a configured endpoint URL, tolerating a
// bare "host" or "host:port" for the variables that are sometimes written
// that way.
func HostOf(raw string) string {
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

// ErrBlocked is returned when a request targets a host outside the allowlist.
// Callers that surface errors to users should not echo it verbatim; it names
// internal configuration.
type ErrBlocked struct{ Host string }

func (e *ErrBlocked) Error() string {
	return fmt.Sprintf("egress to %q is not on the allowlist", e.Host)
}

// ErrDisallowedAddress is returned when an allowlisted host resolves to an
// address no request may target (see isDisallowedIP).
type ErrDisallowedAddress struct{ Host, Addr string }

func (e *ErrDisallowedAddress) Error() string {
	return fmt.Sprintf("%s resolves to disallowed address %s", e.Host, e.Addr)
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
			return nil, &ErrDisallowedAddress{Host: host, Addr: ipStr}
		}
	}
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	// Dial the validated literal, not the name, so no second resolution can
	// return a different answer than the one just checked.
	return dialer.DialContext(ctx, network, net.JoinHostPort(ips[0], port))
}

// Transport returns an http.Transport whose dials are allowlisted. base may be
// nil, in which case a clone of http.DefaultTransport's settings is used.
//
// With EGRESS_PROXY set (see egressProxy), every request instead goes
// through that proxy, and the transport dials nothing else.
func Transport(base *http.Transport) *http.Transport {
	if base == nil {
		base, _ = http.DefaultTransport.(*http.Transport)
	}
	t := base.Clone()
	proxy, err := egressProxy()
	switch {
	case err != nil:
		// Fail closed: the setting says there is no direct route out.
		t.Proxy = func(*http.Request) (*url.URL, error) { return nil, err }
		t.DialContext = func(context.Context, string, string) (net.Conn, error) { return nil, err }
	case proxy != nil:
		t.Proxy = func(req *http.Request) (*url.URL, error) {
			if !Allowed(req.URL.Host) {
				return nil, &ErrBlocked{Host: req.URL.Host}
			}
			return proxy, nil
		}
		t.DialContext = dialOnly(proxyAddr(proxy))
	default:
		t.DialContext = DialContext
	}
	return t
}

// egressProxy reads EGRESS_PROXY: the http:// address of a proxy that every
// guarded request goes through, for a process whose network has no route out
// (the ingestion worker in docker-compose.yml, through egress-gateway). The
// allowlist is checked here before a request leaves; the proxy does the
// dialing, and so the address checks (egressgateway dials with DialContext).
// Unset, requests dial directly. An unusable value is an error, and no
// request goes out.
func egressProxy() (*url.URL, error) {
	raw := strings.TrimSpace(os.Getenv("EGRESS_PROXY"))
	if raw == "" {
		return nil, nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" || u.Hostname() == "" || u.User != nil {
		return nil, fmt.Errorf("EGRESS_PROXY=%q: want http://host:port", raw)
	}
	return u, nil
}

// proxyAddr is the host:port the transport dials for proxy u.
func proxyAddr(u *url.URL) string {
	port := u.Port()
	if port == "" {
		port = "80"
	}
	return net.JoinHostPort(strings.ToLower(u.Hostname()), port)
}

// dialOnly dials addr and refuses any other address.
func dialOnly(addr string) func(context.Context, string, string) (net.Conn, error) {
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	return func(ctx context.Context, network, got string) (net.Conn, error) {
		if !strings.EqualFold(got, addr) {
			return nil, fmt.Errorf("egress goes through EGRESS_PROXY %s, not directly to %s", addr, got)
		}
		return dialer.DialContext(ctx, network, addr)
	}
}

// RoundTripper is Transport as an http.RoundTripper, for composing with
// wrappers such as reqmetrics.Transport.
func RoundTripper() http.RoundTripper { return Transport(nil) }

// CheckRedirect rejects a redirect chain that leaves the allowlist. The dialer
// would refuse anyway; failing here gives a clearer error.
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
