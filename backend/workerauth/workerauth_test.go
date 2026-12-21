package workerauth

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func serve(t *testing.T, authorization string) int {
	t.Helper()
	h := Require(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	req := httptest.NewRequest(http.MethodPost, "/wake", nil)
	if authorization != "" {
		req.Header.Set("Authorization", authorization)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w.Code
}

func TestRequireRefusesWithoutTheToken(t *testing.T) {
	t.Setenv(EnvVar, "s3cret-token")
	for _, h := range []string{"", "Bearer", "Bearer wrong", "Basic s3cret-token", "s3cret-token", "Bearer s3cret-token-and-more"} {
		if code := serve(t, h); code != http.StatusUnauthorized {
			t.Errorf("Authorization %q: status %d, want 401", h, code)
		}
	}
	if code := serve(t, "Bearer s3cret-token"); code != http.StatusNoContent {
		t.Errorf("right token: status %d, want 204", code)
	}
}

// An install that has not set the token keeps working.
func TestRequireIsOpenWithoutAConfiguredToken(t *testing.T) {
	t.Setenv(EnvVar, "")
	if code := serve(t, ""); code != http.StatusNoContent {
		t.Errorf("status %d, want 204", code)
	}
}

func TestSetHeaderSendsWhatRequireAccepts(t *testing.T) {
	t.Setenv(EnvVar, " s3cret-token\n")
	req := httptest.NewRequest(http.MethodPost, "/wake", nil)
	SetHeader(req)
	if code := serve(t, req.Header.Get("Authorization")); code != http.StatusNoContent {
		t.Errorf("status %d with the header SetHeader set", code)
	}

	t.Setenv(EnvVar, "")
	req = httptest.NewRequest(http.MethodPost, "/wake", nil)
	SetHeader(req)
	if got := req.Header.Get("Authorization"); got != "" {
		t.Errorf("SetHeader without a token set %q", got)
	}
}
