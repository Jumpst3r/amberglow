// Package clientlog accepts error reports from the browser and writes them to
// the application log, so a crash in the frontend is visible next to the API
// records it came with instead of only in the reader's devtools.
//
// Everything in a report is untrusted and possibly sensitive: it is bounded,
// URLs are reduced with logsafe (share links carry their token in the path),
// and the record is logged at WARN so a noisy browser cannot trip the
// backend error-rate alert.
package clientlog

import (
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/logsafe"
)

// maxBody bounds the request body. A report is a message and a stack.
const maxBody = 16 << 10

// Field limits, in bytes.
const (
	maxMessage   = 1000
	maxStack     = 4000
	maxShort     = 120
	maxUserAgent = 200
)

var allowedKinds = map[string]bool{
	"render":             true, // React error boundary
	"error":              true, // window.onerror
	"unhandledrejection": true,
}

// Report is the JSON body the frontend posts.
type Report struct {
	Kind           string `json:"kind"`
	Message        string `json:"message"`
	Stack          string `json:"stack"`
	ComponentStack string `json:"component_stack"`
	Boundary       string `json:"boundary"`
	Page           string `json:"page"`
	Release        string `json:"release"`
	// RequestID is the X-Request-ID of the most recent failed API response,
	// if there was one shortly before the error: often the cause.
	RequestID string `json:"request_id"`
}

// Handler logs one client error report and answers 204.
func Handler(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxBody)
	var r Report
	if err := c.ShouldBindJSON(&r); err != nil {
		c.Status(http.StatusBadRequest)
		return
	}
	kind := strings.ToLower(strings.TrimSpace(r.Kind))
	if !allowedKinds[kind] {
		c.Status(http.StatusBadRequest)
		return
	}

	attrs := []slog.Attr{
		slog.String("event", "client.error"),
		slog.String("component", "frontend"),
		slog.String("kind", kind),
		slog.String("page", SanitizePath(r.Page)),
		slog.String("release", clip(r.Release, maxShort)),
		slog.String("user_agent", clip(c.GetHeader("User-Agent"), maxUserAgent)),
	}
	if r.Boundary != "" {
		attrs = append(attrs, slog.String("boundary", clip(r.Boundary, maxShort)))
	}
	if r.Stack != "" {
		attrs = append(attrs, slog.String("stack", clip(SanitizeText(r.Stack), maxStack)))
	}
	if r.ComponentStack != "" {
		attrs = append(attrs, slog.String("component_stack", clip(r.ComponentStack, maxStack)))
	}
	if id := clip(r.RequestID, maxShort); id != "" && safeID(id) {
		// Not request_id: the context handler already stamps this report's
		// own request id there. This is the earlier, failed one.
		attrs = append(attrs, slog.String("failed_request_id", id))
	}
	msg := clip(SanitizeText(r.Message), maxMessage)
	if msg == "" {
		msg = "(no message)"
	}
	slog.LogAttrs(c.Request.Context(), slog.LevelWarn, "client error: "+msg, attrs...)
	c.Status(http.StatusNoContent)
}

var urlPattern = regexp.MustCompile(`https?://[^\s"'()<>]+`)

// SanitizeText reduces every URL in s. Same-origin bundle URLs keep their
// path — /assets/index-3f2a.js:12:345 is what makes a stack trace useful and
// carries nothing about the reader — while anything else keeps only scheme,
// host and a correlation reference.
func SanitizeText(s string) string {
	return urlPattern.ReplaceAllStringFunc(s, func(raw string) string {
		u, err := url.Parse(raw)
		if err == nil && strings.HasPrefix(u.Path, "/assets/") && u.RawQuery == "" && u.Fragment == "" {
			return u.Scheme + "://" + u.Host + u.Path
		}
		// Keep a trailing :line:col so frames on other origins still sort.
		return logsafe.URL(raw)
	})
}

// SanitizePath keeps only the route of the page: no query or fragment, and
// any segment that looks like a token or identifier replaced by ":id".
func SanitizePath(p string) string {
	p = strings.TrimSpace(p)
	if i := strings.IndexAny(p, "?#"); i >= 0 {
		p = p[:i]
	}
	if u, err := url.Parse(p); err == nil && u.Host != "" {
		p = u.Path
	}
	if p == "" {
		return "-"
	}
	segs := strings.Split(p, "/")
	for i, s := range segs {
		if looksLikeID(s) {
			segs[i] = ":id"
		}
	}
	return clip(strings.Join(segs, "/"), maxShort)
}

func looksLikeID(s string) bool {
	if len(s) < 16 {
		return false
	}
	var digit, upper, lower bool
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9':
			digit = true
		case r >= 'a' && r <= 'z':
			lower = true
		case r >= 'A' && r <= 'Z':
			upper = true
		case r == '-', r == '_':
		default:
			return false
		}
	}
	// Long lower-case slugs ("collections-overview") are routes; random
	// tokens and uuids carry digits or mixed case.
	return digit || (upper && lower)
}

func safeID(s string) bool {
	for _, r := range s {
		if r < 0x21 || r > 0x7e || strings.ContainsRune(`"'\`, r) {
			return false
		}
	}
	return true
}

// clip truncates s to at most n bytes on a rune boundary.
func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	s = s[:n]
	for len(s) > 0 && !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s + "…"
}
