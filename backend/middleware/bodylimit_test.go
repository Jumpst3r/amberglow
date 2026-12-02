package middleware

import (
	"bytes"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func bodyLimitRouter() *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(BodyLimit(1 << 10))
	read := func(c *gin.Context) {
		n, err := io.Copy(io.Discard, c.Request.Body)
		if BodyTooLarge(err) {
			RespondBodyTooLarge(c)
			return
		}
		c.JSON(http.StatusOK, gin.H{"read": n})
	}
	r.POST("/small", read)
	r.POST("/big", MaxBody(8<<10), read)
	r.POST("/upload", MaxBody(8<<10), func(c *gin.Context) {
		_, err := c.FormFile("file")
		if err != nil {
			if BodyTooLarge(err) {
				RespondBodyTooLarge(c)
				return
			}
			c.JSON(http.StatusBadRequest, gin.H{"error": "file is required"})
			return
		}
		c.Status(http.StatusOK)
	})
	return r
}

// chunked hides the length, so only the read-time cap can catch it.
type chunked struct{ io.Reader }

func send(r http.Handler, path string, body io.Reader, contentType string) int {
	req := httptest.NewRequest(http.MethodPost, path, body)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w.Code
}

func TestBodyLimit(t *testing.T) {
	r := bodyLimitRouter()
	cases := []struct {
		name string
		path string
		body io.Reader
		want int
	}{
		{"default cap admits a small body", "/small", strings.NewReader(strings.Repeat("a", 1<<10)), 200},
		{"default cap refuses a declared oversize body", "/small", strings.NewReader(strings.Repeat("a", 1<<10+1)), 413},
		{"default cap stops an undeclared oversize body", "/small", chunked{strings.NewReader(strings.Repeat("a", 4<<10))}, 413},
		{"raised cap admits more than the default", "/big", strings.NewReader(strings.Repeat("a", 4<<10)), 200},
		{"raised cap refuses a declared body over it", "/big", strings.NewReader(strings.Repeat("a", 8<<10+1)), 413},
		{"raised cap stops an undeclared body over it", "/big", chunked{strings.NewReader(strings.Repeat("a", 16<<10))}, 413},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := send(r, tc.path, tc.body, ""); got != tc.want {
				t.Errorf("status %d; want %d", got, tc.want)
			}
		})
	}
}

func TestBodyLimitMultipart(t *testing.T) {
	r := bodyLimitRouter()
	form := func(size int) (io.Reader, string) {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		fw, _ := mw.CreateFormFile("file", "a.pdf")
		fw.Write(bytes.Repeat([]byte("x"), size))
		mw.Close()
		return &buf, mw.FormDataContentType()
	}
	body, ct := form(4 << 10)
	if got := send(r, "/upload", body, ct); got != 200 {
		t.Errorf("upload under the cap: status %d", got)
	}
	body, ct = form(16 << 10)
	if got := send(r, "/upload", chunked{body}, ct); got != 413 {
		t.Errorf("undeclared upload over the cap: status %d; want 413", got)
	}
}
