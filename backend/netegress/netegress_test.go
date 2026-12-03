package netegress

import (
	"context"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
)

// resetAllowlist forces the next allowset() call to rebuild from the current
// environment, which the sync.Once would otherwise prevent.
func resetAllowlist(t *testing.T) {
	t.Helper()
	allowedOnce = sync.Once{}
	allowed = nil
	t.Cleanup(func() {
		allowedOnce = sync.Once{}
		allowed = nil
	})
}

func TestAllowedKnownHosts(t *testing.T) {
	resetAllowlist(t)
	for _, h := range []string{"arxiv.org", "api.crossref.org", "api.openalex.org", "ARXIV.ORG", "arxiv.org:443"} {
		if !Allowed(h) {
			t.Errorf("Allowed(%q) = false, want true", h)
		}
	}
}

// Suffix matching would let lookalike hosts through.
func TestAllowedRejectsLookalikesAndInternalTargets(t *testing.T) {
	resetAllowlist(t)
	for _, h := range []string{
		"evil-arxiv.org",
		"arxiv.org.attacker.test",
		"attacker.test",
		"localhost",
		"169.254.169.254",
		"postgres",
		"qdrant",
		"",
	} {
		if Allowed(h) {
			t.Errorf("Allowed(%q) = true, want false", h)
		}
	}
}

func TestAllowedFromEndpointEnv(t *testing.T) {
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "https://otel.example.com/v1/traces")
	t.Setenv("LANGSMITH_ENDPOINT", "langsmith.internal.example:443")
	resetAllowlist(t)

	if !Allowed("otel.example.com") {
		t.Error("configured OTLP endpoint should be allowed")
	}
	if !Allowed("langsmith.internal.example") {
		t.Error("bare host:port endpoint should be parsed and allowed")
	}
}

func TestAllowedFromEnvOverride(t *testing.T) {
	t.Setenv("EGRESS_ALLOWED_HOSTS", "mirror.example.org, Second.Example.Org ")
	resetAllowlist(t)

	if !Allowed("mirror.example.org") {
		t.Error("EGRESS_ALLOWED_HOSTS entry should be allowed")
	}
	if !Allowed("second.example.org") {
		t.Error("EGRESS_ALLOWED_HOSTS entries should be lowercased and trimmed")
	}
	if Allowed("third.example.org") {
		t.Error("unlisted host should stay blocked")
	}
}

func TestCheckRedirectBlocksOffAllowlistTarget(t *testing.T) {
	resetAllowlist(t)
	u, _ := url.Parse("http://169.254.169.254/latest/meta-data/")
	err := CheckRedirect(&http.Request{URL: u}, nil)
	var blocked *ErrBlocked
	if err == nil || !asErrBlocked(err, &blocked) {
		t.Fatalf("CheckRedirect to metadata endpoint = %v, want ErrBlocked", err)
	}
}

func TestCheckRedirectAllowsListedTarget(t *testing.T) {
	resetAllowlist(t)
	u, _ := url.Parse("https://arxiv.org/pdf/2409.19091.pdf")
	if err := CheckRedirect(&http.Request{URL: u}, nil); err != nil {
		t.Fatalf("CheckRedirect to arxiv = %v, want nil", err)
	}
}

func TestCheckRedirectStopsLongChains(t *testing.T) {
	resetAllowlist(t)
	u, _ := url.Parse("https://arxiv.org/x")
	via := make([]*http.Request, 10)
	if err := CheckRedirect(&http.Request{URL: u}, via); err == nil {
		t.Fatal("expected a redirect-chain limit")
	}
}

// The dialer is the enforcement point that covers redirects too, so it must
// refuse before any connection is attempted.
func TestDialContextBlocksDisallowedHost(t *testing.T) {
	resetAllowlist(t)
	_, err := DialContext(context.Background(), "tcp", "attacker.test:80")
	if err == nil {
		t.Fatal("expected a blocked dial")
	}
	if !strings.Contains(err.Error(), "allowlist") {
		t.Errorf("error %q should name the allowlist", err)
	}
}

func TestIsDisallowedIP(t *testing.T) {
	disallowed := []string{"127.0.0.1", "10.0.0.5", "192.168.1.1", "172.16.0.1", "169.254.169.254", "0.0.0.0", "::1", "fe80::1"}
	for _, s := range disallowed {
		if !isDisallowedIP(net.ParseIP(s)) {
			t.Errorf("isDisallowedIP(%s) = false, want true", s)
		}
	}
	for _, s := range []string{"8.8.8.8", "151.101.1.140", "2606:4700::1111"} {
		if isDisallowedIP(net.ParseIP(s)) {
			t.Errorf("isDisallowedIP(%s) = true, want false", s)
		}
	}
}

func TestHostOf(t *testing.T) {
	cases := map[string]string{
		"https://api.example.com/v1/": "api.example.com",
		"api.example.com":             "api.example.com",
		"api.example.com:8080":        "api.example.com",
		"HTTPS://API.EXAMPLE.COM":     "api.example.com",
		"":                            "",
	}
	for in, want := range cases {
		if got := HostOf(in); got != want {
			t.Errorf("HostOf(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestClientUsesGuardedTransport(t *testing.T) {
	resetAllowlist(t)
	c := Client(0)
	if c.Transport == nil {
		t.Fatal("client has no transport")
	}
	if c.CheckRedirect == nil {
		t.Fatal("client has no redirect policy")
	}
	tr, ok := c.Transport.(*http.Transport)
	if !ok || tr.DialContext == nil {
		t.Fatal("client transport is not the guarded dialer")
	}
}

func asErrBlocked(err error, target **ErrBlocked) bool {
	b, ok := err.(*ErrBlocked)
	if ok {
		*target = b
	}
	return ok
}

func TestAllowedFromDeploymentHosts(t *testing.T) {
	saved := ExtraHosts
	ExtraHosts = func() []string { return []string{" Mail.Example.COM "} }
	t.Cleanup(func() { ExtraHosts = saved })
	resetAllowlist(t)

	if !Allowed("mail.example.com") {
		t.Error("a host the deployment adds should be allowed")
	}
}

func TestTransportWithoutProxyDialsDirectly(t *testing.T) {
	resetAllowlist(t)
	t.Setenv("EGRESS_PROXY", "")
	tr := Transport(nil)
	// Unchanged from before EGRESS_PROXY existed: the guarded dialer, and
	// http.DefaultTransport's own proxy setting.
	if tr.Proxy == nil {
		t.Fatal("lost http.DefaultTransport's Proxy")
	}
	if _, err := tr.DialContext(context.Background(), "tcp", "127.0.0.1:80"); err == nil {
		t.Fatal("direct dial to an off-allowlist host was not refused")
	}
}

func TestTransportWithProxy(t *testing.T) {
	resetAllowlist(t)
	t.Setenv("EGRESS_PROXY", "http://Egress-Gateway:8080")
	tr := Transport(nil)

	got, err := tr.Proxy(&http.Request{URL: &url.URL{Scheme: "https", Host: "api.crossref.org"}})
	if err != nil || got == nil || got.Host != "Egress-Gateway:8080" {
		t.Fatalf("allowlisted host: proxy %v, err %v", got, err)
	}
	var blocked *ErrBlocked
	if _, err := tr.Proxy(&http.Request{URL: &url.URL{Scheme: "https", Host: "evil.example"}}); !asErrBlocked(err, &blocked) {
		t.Fatalf("off-allowlist host: err %v, want ErrBlocked", err)
	}
	// Only the proxy is ever dialed.
	if _, err := tr.DialContext(context.Background(), "tcp", "api.crossref.org:443"); err == nil {
		t.Fatal("dialed past the proxy")
	}
}

func TestTransportWithBadProxyFailsClosed(t *testing.T) {
	resetAllowlist(t)
	for _, bad := range []string{"egress-gateway:8080", "https://egress-gateway", "socks5://x:1080", "http://user:pw@x:1"} {
		t.Setenv("EGRESS_PROXY", bad)
		tr := Transport(nil)
		if _, err := tr.Proxy(&http.Request{URL: &url.URL{Scheme: "https", Host: "api.crossref.org"}}); err == nil {
			t.Errorf("EGRESS_PROXY=%q: request allowed", bad)
		}
		if _, err := tr.DialContext(context.Background(), "tcp", "api.crossref.org:443"); err == nil {
			t.Errorf("EGRESS_PROXY=%q: dial allowed", bad)
		}
	}
}

func TestProxyAddr(t *testing.T) {
	for raw, want := range map[string]string{
		"http://egress-gateway:8080": "egress-gateway:8080",
		"http://Gateway":             "gateway:80",
	} {
		u, _ := url.Parse(raw)
		if got := proxyAddr(u); got != want {
			t.Errorf("proxyAddr(%s) = %s, want %s", raw, got, want)
		}
	}
}
