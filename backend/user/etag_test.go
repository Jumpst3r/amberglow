package user

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestEtagMatches(t *testing.T) {
	const tag = `"abc"`
	cases := []struct {
		header string
		want   bool
	}{
		{"", false},
		{`"abc"`, true},
		{`W/"abc"`, true}, // Cloudflare weakens compressed responses' tags
		{`"xyz", W/"abc"`, true},
		{`"xyz"`, false},
		{`*`, true},
	}
	for _, tc := range cases {
		if got := etagMatches(tc.header, tag); got != tc.want {
			t.Errorf("etagMatches(%q) = %v, want %v", tc.header, got, tc.want)
		}
	}
}

func TestWriteJSONWithETagRevalidates(t *testing.T) {
	gin.SetMode(gin.TestMode)
	body := []byte(`[{"id":"1"}]`)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/", nil)
	writeJSONWithETag(c, body)
	if w.Code != http.StatusOK || w.Body.String() != string(body) {
		t.Fatalf("first read: got %d %q", w.Code, w.Body.String())
	}
	etag := w.Header().Get("ETag")
	if etag == "" {
		t.Fatal("no ETag on first read")
	}

	w = httptest.NewRecorder()
	c, _ = gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/", nil)
	c.Request.Header.Set("If-None-Match", "W/"+etag)
	writeJSONWithETag(c, body)
	c.Writer.WriteHeaderNow()
	if w.Code != http.StatusNotModified || w.Body.Len() != 0 {
		t.Fatalf("revalidation: got %d with %d body bytes, want empty 304", w.Code, w.Body.Len())
	}
}
