package auth

import (
	"net/http"
	"net/url"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/middleware"
)

// With OAUTH_CALLBACK_HOSTS set, a callback completes only on a listed host,
// on the provider's own path and its aliases alike.
func TestCallbackOnlyOnListedHosts(t *testing.T) {
	e := newFlowEnv(t)
	login := unique("host")
	e.github.identities["h"] = &ProviderIdentity{Provider: "github", Subject: unique("h"), Login: login}

	// httptest requests arrive on example.com.
	t.Setenv(CallbackHostsEnv, "app.test, api.app.test")
	for _, path := range []string{"/api/auth/github/callback", "/api/auth/callback"} {
		b := newBrowser()
		w := e.do(b, http.MethodGet, "/api/auth/github/login")
		loc, _ := url.Parse(w.Header().Get("Location"))
		w = e.do(b, http.MethodGet, path+"?code=h&state="+url.QueryEscape(loc.Query().Get("state")))
		dest, _ := url.Parse(w.Header().Get("Location"))
		if dest.Path != "/login" || dest.Query().Get("error") != "auth_failed" {
			t.Errorf("%s on an unlisted host redirected to %s; want /login?error=auth_failed", path, dest)
		}
		if got := e.me(b); got != "" {
			e.track(got)
			t.Fatalf("%s on an unlisted host signed in as %q", path, got)
		}
	}

	t.Setenv(CallbackHostsEnv, "APP.test,example.com:443")
	b := newBrowser()
	e.signIn(b, "github", "h", "")
	got := e.me(b)
	e.track(got)
	if got != login {
		t.Fatalf("callback on a listed host signed in as %q; want %q", got, login)
	}

	// A deployment's edge can report the host the browser addressed.
	prev := middleware.PublicHostResolver
	middleware.PublicHostResolver = func(*gin.Context) (string, bool) { return "app.test", true }
	t.Cleanup(func() { middleware.PublicHostResolver = prev })
	t.Setenv(CallbackHostsEnv, "app.test")
	b2 := newBrowser()
	e.signIn(b2, "github", "h", "")
	if got := e.me(b2); got != login {
		t.Fatalf("callback the edge reports on a listed host signed in as %q; want %q", got, login)
	}
}

func TestNormalizeHost(t *testing.T) {
	for in, want := range map[string]string{" App.Test ": "app.test", "app.test:443": "app.test", "app.test.": "app.test", "localhost:8080": "localhost:8080", "": ""} {
		if got := normalizeHost(in); got != want {
			t.Errorf("normalizeHost(%q) = %q; want %q", in, got, want)
		}
	}
}
