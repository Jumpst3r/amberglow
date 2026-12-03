package clientlog

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestSanitizePath(t *testing.T) {
	cases := map[string]string{
		"/library?q=secret#x":                          "/library",
		"/share/conversation/AbC123dEf456GhI789jKl0":   "/share/conversation/:id",
		"https://app.example.org/doc/3f2a9c1e-77b0-4c": "/doc/:id",
		"/collections-overview-page":                   "/collections-overview-page",
		"":                                             "-",
	}
	for in, want := range cases {
		if got := SanitizePath(in); got != want {
			t.Errorf("SanitizePath(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSanitizeTextKeepsBundleFramesOnly(t *testing.T) {
	in := "TypeError at https://app.example.org/assets/index-3f2a.js:12:345 loading https://papers.example.edu/secure/doc.pdf?token=abc"
	got := SanitizeText(in)
	if !strings.Contains(got, "https://app.example.org/assets/index-3f2a.js:12:345") {
		t.Fatalf("bundle frame lost: %q", got)
	}
	if strings.Contains(got, "token=abc") || strings.Contains(got, "/secure/") {
		t.Fatalf("private URL leaked: %q", got)
	}
}

func TestHandlerLogsSanitizedWarning(t *testing.T) {
	gin.SetMode(gin.TestMode)
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	r := gin.New()
	r.POST("/client-errors", Handler)

	body := `{"kind":"render","message":"Cannot read properties of undefined","page":"/share/conversation/AbC123dEf456GhI789jKl0?x=1","request_id":"abc123","boundary":"Library"}`
	res := httptest.NewRecorder()
	r.ServeHTTP(res, httptest.NewRequest(http.MethodPost, "/client-errors", strings.NewReader(body)))
	if res.Code != http.StatusNoContent {
		t.Fatalf("status = %d", res.Code)
	}
	var rec map[string]any
	if err := json.Unmarshal(buf.Bytes(), &rec); err != nil {
		t.Fatalf("decode %q: %v", buf.String(), err)
	}
	if rec["level"] != "WARN" || rec["event"] != "client.error" || rec["page"] != "/share/conversation/:id" ||
		rec["failed_request_id"] != "abc123" || rec["kind"] != "render" {
		t.Fatalf("record = %v", rec)
	}
}

func TestHandlerRejectsUnknownKindAndOversizedBody(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.POST("/client-errors", Handler)

	res := httptest.NewRecorder()
	r.ServeHTTP(res, httptest.NewRequest(http.MethodPost, "/client-errors", strings.NewReader(`{"kind":"anything"}`)))
	if res.Code != http.StatusBadRequest {
		t.Fatalf("unknown kind: status = %d", res.Code)
	}

	big := `{"kind":"error","message":"` + strings.Repeat("x", maxBody) + `"}`
	res = httptest.NewRecorder()
	r.ServeHTTP(res, httptest.NewRequest(http.MethodPost, "/client-errors", strings.NewReader(big)))
	if res.Code != http.StatusBadRequest {
		t.Fatalf("oversized body: status = %d", res.Code)
	}
}
