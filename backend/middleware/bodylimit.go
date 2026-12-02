package middleware

import (
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/gin-gonic/gin"
)

// Request body limits.
//
// Every request body is capped at DefaultBodyLimit by BodyLimit, registered
// once on the engine. The few routes that take more (file uploads, MCP)
// raise their own cap with MaxBody, which also refuses a declared
// Content-Length over the cap before anything is read. Without a cap, any
// signed-in caller could make the API decode an arbitrarily large JSON
// document into memory, or spool an arbitrarily large multipart body to disk
// before the handler got to look at the file size.

// DefaultBodyLimit is the cap on a request body unless its route sets
// another with MaxBody. Ordinary JSON requests are a few kilobytes.
const DefaultBodyLimit int64 = 1 << 20

// MultipartOverhead is what an upload route adds to its largest file for the
// other form fields and the multipart framing.
const MultipartOverhead int64 = 1 << 20

// cappedBody is http.MaxBytesReader with a limit a route can still change
// before the body is first read. It also fails a body whose declared
// Content-Length is over the limit on the first read, before reading any of
// it.
type cappedBody struct {
	r        io.ReadCloser
	w        http.ResponseWriter
	limit    int64
	declared int64
	n        int64
	err      error
}

func (b *cappedBody) Read(p []byte) (int, error) {
	if b.err != nil {
		return 0, b.err
	}
	if b.declared > b.limit {
		b.fail()
		return 0, b.err
	}
	if len(p) == 0 {
		return 0, nil
	}
	remaining := b.limit - b.n
	if int64(len(p)) > remaining+1 {
		p = p[:remaining+1]
	}
	n, err := b.r.Read(p)
	if int64(n) <= remaining {
		b.n += int64(n)
		b.err = err
		return n, err
	}
	b.n = b.limit
	b.fail()
	return int(remaining), b.err
}

func (b *cappedBody) fail() {
	b.err = &http.MaxBytesError{Limit: b.limit}
	// The rest of the body is not read, so the connection cannot be reused.
	b.w.Header().Set("Connection", "close")
}

func (b *cappedBody) Close() error { return b.r.Close() }

// BodyLimit caps every request body at limit. Register it on the engine
// before any route.
func BodyLimit(limit int64) gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.Request.Body != nil && c.Request.Body != http.NoBody {
			c.Request.Body = &cappedBody{r: c.Request.Body, w: c.Writer, limit: limit, declared: c.Request.ContentLength}
		}
		c.Next()
	}
}

// MaxBody sets this route's body cap to limit, replacing BodyLimit's, and
// refuses a declared Content-Length over it with 413 straight away. Put it
// first in the route's handlers, before anything that reads the body or
// spends a rate-limit token.
func MaxBody(limit int64) gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.Request.ContentLength > limit {
			refuseTooLarge(c, limit)
			return
		}
		switch b := c.Request.Body.(type) {
		case nil:
		case *cappedBody:
			if b.n == 0 && b.err == nil {
				b.limit = limit
			}
		default:
			if b != http.NoBody {
				c.Request.Body = &cappedBody{r: b, w: c.Writer, limit: limit, declared: c.Request.ContentLength}
			}
		}
		c.Next()
	}
}

func refuseTooLarge(c *gin.Context, limit int64) {
	c.Header("Connection", "close")
	c.AbortWithStatusJSON(http.StatusRequestEntityTooLarge, gin.H{
		"error": fmt.Sprintf("request body exceeds the %s limit", humanBytes(limit)),
		"code":  "body_too_large",
	})
}

// BodyTooLarge reports whether err comes from reading past a body cap.
// Handlers use it to answer 413 instead of a generic 400.
func BodyTooLarge(err error) bool {
	var mbe *http.MaxBytesError
	return errors.As(err, &mbe)
}

// RespondBodyTooLarge answers 413 for a body that hit its cap mid-read.
func RespondBodyTooLarge(c *gin.Context) {
	c.Header("Connection", "close")
	c.JSON(http.StatusRequestEntityTooLarge, gin.H{
		"error": "request body too large",
		"code":  "body_too_large",
	})
}

func humanBytes(n int64) string {
	switch {
	case n >= 1<<20 && n%(1<<20) == 0:
		return fmt.Sprintf("%d MiB", n>>20)
	case n >= 1<<10 && n%(1<<10) == 0:
		return fmt.Sprintf("%d KiB", n>>10)
	default:
		return fmt.Sprintf("%d bytes", n)
	}
}
