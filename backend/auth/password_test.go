package auth

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/Jumpst3r/amberglow/backend/middleware"
)

func TestPasswordMatches(t *testing.T) {
	t.Setenv("AMBERGLOW_PASSWORD", "correct horse")
	initPassword()
	t.Cleanup(func() { passwordDigest = nil })
	if !passwordMatches("correct horse") {
		t.Error("the configured password was refused")
	}
	if middleware.ResolveRole(OwnerID) != "admin" {
		t.Error("the single user should get the admin console")
	}
	for _, wrong := range []string{"", "correct", "correct horse ", "Correct horse"} {
		if passwordMatches(wrong) {
			t.Errorf("%q was accepted", wrong)
		}
	}
}

func TestNoPasswordAcceptsNothing(t *testing.T) {
	t.Setenv("AMBERGLOW_PASSWORD", "")
	initPassword()
	if passwordMatches("") || SignInConfigured() {
		t.Error("with no password set, an empty attempt signed in")
	}
}

func TestPasswordFromFile(t *testing.T) {
	path := t.TempDir() + "/pw"
	if err := writeFile(path, "from-a-secret\n"); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AMBERGLOW_PASSWORD", "ignored")
	t.Setenv("AMBERGLOW_PASSWORD_FILE", path)
	initPassword()
	t.Cleanup(func() { passwordDigest = nil })
	if !passwordMatches("from-a-secret") || passwordMatches("ignored") {
		t.Error("the file's password (without its trailing newline) should win")
	}
}

func TestPasswordSignIn(t *testing.T) {
	e := newFlowEnv(t)
	providers = nil // single-user: no OAuth providers
	t.Setenv("AMBERGLOW_PASSWORD", "s3cret")
	initPassword()
	t.Cleanup(func() { passwordDigest = nil })
	e.track(OwnerID)

	w := e.do(newBrowser(), http.MethodGet, "/api/auth/providers")
	var prov struct{ Providers []string }
	_ = json.Unmarshal(w.Body.Bytes(), &prov)
	if len(prov.Providers) != 1 || prov.Providers[0] != "password" {
		t.Errorf("providers = %v; want [password]", prov.Providers)
	}

	b := newBrowser()
	if w := e.post(b, "/api/auth/password", `{"password":"wrong"}`); w.Code != http.StatusUnauthorized {
		t.Errorf("wrong password: %d", w.Code)
	}
	if got := e.me(b); got != "" {
		t.Errorf("signed in as %q after a wrong password", got)
	}
	if w := e.post(b, "/api/auth/password", `{"password":"s3cret"}`); w.Code != http.StatusOK {
		t.Fatalf("right password: %d %s", w.Code, w.Body)
	}
	if got := e.me(b); got != OwnerID {
		t.Errorf("signed in as %q; want %q", got, OwnerID)
	}
}

// post sends a JSON body from browser b, keeping its cookies.
func (e *flowEnv) post(b *browser, target, body string) *httptest.ResponseRecorder {
	e.t.Helper()
	req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	for k, v := range b.cookies {
		req.AddCookie(&http.Cookie{Name: k, Value: v})
	}
	w := httptest.NewRecorder()
	e.router.ServeHTTP(w, req)
	for _, c := range w.Result().Cookies() {
		if c.MaxAge < 0 || c.Value == "" {
			delete(b.cookies, c.Name)
		} else {
			b.cookies[c.Name] = c.Value
		}
	}
	return w
}

func writeFile(path, content string) error {
	return os.WriteFile(path, []byte(content), 0o600)
}
