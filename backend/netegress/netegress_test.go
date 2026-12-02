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

// Suffix matching is the classic way an allowlist is defeated; this asserts we
// never adopted it.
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
	t.Setenv("AZURE_OPENAI_ENDPOINT", "https://my-resource.openai.azure.com/")
	t.Setenv("LANGSMITH_ENDPOINT", "langsmith.internal.example:443")
	resetAllowlist(t)

	if !Allowed("my-resource.openai.azure.com") {
		t.Error("configured Azure OpenAI endpoint should be allowed")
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
		if got := hostOf(in); got != want {
			t.Errorf("hostOf(%q) = %q, want %q", in, got, want)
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

func TestAllowedFromACSConfig(t *testing.T) {
	t.Setenv("ACS_ENDPOINT", "https://mail-prod.communication.azure.com")
	t.Setenv("ACS_CONNECTION_STRING", "endpoint=https://mail-dev.communication.azure.com/;accesskey=a2V5")
	resetAllowlist(t)

	if !Allowed("mail-prod.communication.azure.com") {
		t.Error("ACS_ENDPOINT host should be allowed")
	}
	if !Allowed("mail-dev.communication.azure.com") {
		t.Error("the endpoint inside ACS_CONNECTION_STRING should be allowed")
	}
}
