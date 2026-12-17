package auth

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func (e *flowEnv) signedInBrowser(t *testing.T) (*browser, string) {
	t.Helper()
	login := unique("logout")
	e.github.identities["gh"] = &ProviderIdentity{Provider: "github", Subject: unique("9"), Login: login, Email: login + "@example.com", EmailVerified: true}
	b := newBrowser()
	e.signIn(b, "github", "gh", "")
	userID := e.me(b)
	if userID == "" {
		t.Fatal("not signed in")
	}
	e.track(userID)
	return b, userID
}

// A GET on the sign-out URL (an <img> in a shared answer, a link on another
// site) signs no one out: it only offers a button.
func TestLogoutGetOnlyShowsAButton(t *testing.T) {
	e := newFlowEnv(t)
	b, userID := e.signedInBrowser(t)

	w := e.do(b, http.MethodGet, "/api/auth/logout")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `<form method="post">`) {
		t.Fatalf("GET logout: %d %s", w.Code, w.Body.String())
	}
	if got := e.me(b); got != userID {
		t.Fatalf("GET logout signed the browser out")
	}
}

// A POST that carries the session cookie signs out. One without it (a form
// on another site: the cookie is SameSite=Strict) changes nothing.
func TestLogoutPost(t *testing.T) {
	e := newFlowEnv(t)
	b, userID := e.signedInBrowser(t)

	if w := e.do(newBrowser(), http.MethodPost, "/api/auth/logout"); w.Code != http.StatusNoContent {
		t.Fatalf("cookieless POST: %d", w.Code)
	}
	if got := e.me(b); got != userID {
		t.Fatal("signed out by a request that did not carry the session")
	}

	if w := e.do(b, http.MethodPost, "/api/auth/logout"); w.Code != http.StatusNoContent {
		t.Fatalf("POST logout: %d", w.Code)
	}
	if got := e.me(b); got != "" {
		t.Fatal("still signed in after POST logout")
	}
}

// The sign-out page's form goes back to the app.
func TestLogoutFormRedirects(t *testing.T) {
	e := newFlowEnv(t)
	b, _ := e.signedInBrowser(t)
	req := httptest.NewRequest(http.MethodPost, "/api/auth/logout", strings.NewReader(""))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for k, v := range b.cookies {
		req.AddCookie(&http.Cookie{Name: k, Value: v})
	}
	w := httptest.NewRecorder()
	e.router.ServeHTTP(w, req)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "https://app.test" {
		t.Fatalf("form POST: %d to %q", w.Code, w.Header().Get("Location"))
	}
	cleared := false
	for _, c := range w.Result().Cookies() {
		if c.Name == "auth_token" && c.MaxAge < 0 {
			cleared = true
		}
	}
	if !cleared {
		t.Fatal("form POST did not clear the session cookie")
	}
}
