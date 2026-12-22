package user

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/middleware"
	"github.com/Jumpst3r/amberglow/backend/oafetch"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// A link whose site answers with something other than the PDF is refused in
// words the reader can act on; the site's status line and content type stay
// in the log.
func TestImportFromURLExplainsWhatTheSiteSent(t *testing.T) {
	requireTestDB(t)
	prevCheck, prevClient := checkImportable, openAccessHTTPClient
	checkImportable = func(context.Context, string) (oafetch.License, error) { return oafetch.License{}, nil }
	t.Cleanup(func() { checkImportable, openAccessHTTPClient = prevCheck, prevClient })

	for _, tc := range []struct {
		name, contentType string
		upstream          int
		status            int
		want              string
	}{
		{"a web page", "text/html; charset=utf-8", http.StatusOK, http.StatusBadRequest, msgLinkNotPDF},
		{"a refusal", "text/html", http.StatusForbidden, http.StatusBadGateway, msgDownloadFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			openAccessHTTPClient = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode: tc.upstream, Status: http.StatusText(tc.upstream), Request: r,
					Header: http.Header{"Content-Type": {tc.contentType}}, Body: io.NopCloser(strings.NewReader("<p>no")),
				}, nil
			})}
			code, got := postImportFromURL(t, "upload-messages@example.com", map[string]string{"url": "https://arxiv.org/pdf/2101.99999"})
			if code != tc.status || got["error"] != tc.want {
				t.Errorf("status %d, body %v; want %d %q", code, got, tc.status, tc.want)
			}
		})
	}
}

func TestImportFromURLExplainsABadLink(t *testing.T) {
	for link, want := range map[string]string{
		"not a link":                    msgBadLink,
		"https://example.org/paper.pdf": msgHostUnsupported,
	} {
		if code, got := postImportFromURL(t, "upload-messages@example.com", map[string]string{"url": link}); code != http.StatusBadRequest || got["error"] != want {
			t.Errorf("%q: status %d, body %v; want 400 %q", link, code, got, want)
		}
	}
	// The parser's own message names Go types and stays out of the answer.
	if code, got := postImportFromURL(t, "upload-messages@example.com", map[string]string{}); code != http.StatusBadRequest || got["error"] != msgBadRequest {
		t.Errorf("no link: status %d, body %v", code, got)
	}
}

func TestExtractMetadataExplainsAFileItRefuses(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.POST("/extract", func(c *gin.Context) {
		c.Set("user", &middleware.UserClaims{Email: "upload-messages@example.com"})
		extractMetadataHandler(c)
	})
	post := func(field, name string) (int, any) {
		var body bytes.Buffer
		form := multipart.NewWriter(&body)
		part, _ := form.CreateFormFile(field, name)
		_, _ = part.Write([]byte("hello"))
		_ = form.Close()
		req := httptest.NewRequest(http.MethodPost, "/extract", &body)
		req.Header.Set("Content-Type", form.FormDataContentType())
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		var got map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &got)
		return w.Code, got["error"]
	}
	if code, msg := post("file", "notes.txt"); code != http.StatusBadRequest || msg != msgNotPDF {
		t.Errorf("a text file: %d %v", code, msg)
	}
	if code, msg := post("other", "paper.pdf"); code != http.StatusBadRequest || msg != msgNoFile {
		t.Errorf("no file: %d %v", code, msg)
	}
}
