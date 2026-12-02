package middleware

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"os"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/gin-gonic/gin"
)

// RequestIDHeader is returned on every API response for support/debugging
// correlation with ACA ingress logs.
const RequestIDHeader = "X-Request-ID"

// RequestID returns the correlation ID attached to a request context.
func RequestID(ctx context.Context) string {
	return logging.RequestID(ctx)
}

// RequestLogger emits only actionable access records. Routine successful
// traffic is better represented by ACA's ingress HTTP logs, while application
// stdout remains useful for errors, slow requests, and sampled diagnostics.
func RequestLogger() gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		requestID := incomingRequestID(c.GetHeader(RequestIDHeader))
		ctx := logging.WithRequestID(c.Request.Context(), requestID)
		c.Request = c.Request.WithContext(ctx)
		c.Header(RequestIDHeader, requestID)

		c.Next()

		status := c.Writer.Status()
		duration := time.Since(start)
		if !shouldLogAccess(c.Request.URL.Path, status, duration) {
			return
		}

		level := slog.LevelInfo
		if status >= http.StatusInternalServerError {
			level = slog.LevelError
		} else if status >= http.StatusBadRequest {
			level = slog.LevelWarn
		}

		route := c.FullPath()
		if route == "" {
			route = "<unmatched>"
		}
		attrs := []slog.Attr{
			slog.String("event", "http.request"),
			slog.String("method", c.Request.Method),
			slog.String("route", route),
			slog.Int("status_code", status),
			slog.Int64("duration_ms", duration.Milliseconds()),
		}
		if len(c.Errors) > 0 {
			// Handlers record the cause of a failed response with c.Error(err)
			// rather than each logging it themselves; this is where it lands.
			attrs = append(attrs,
				slog.Int("gin_error_count", len(c.Errors)),
				slog.String("error", truncate(c.Errors.String(), maxErrorLen)),
			)
		}
		slog.LogAttrs(c.Request.Context(), level, "http request", attrs...)
	}
}

// StructuredRecovery turns panics into one structured error record and keeps
// the response behavior of Gin's default recovery middleware.
func StructuredRecovery() gin.HandlerFunc {
	return gin.CustomRecoveryWithWriter(io.Discard, func(c *gin.Context, recovered any) {
		slog.ErrorContext(c.Request.Context(), "panic recovered",
			slog.String("event", "panic.recovered"),
			slog.String("goroutine", "http"),
			slog.String("route", c.FullPath()),
			slog.String("panic", fmt.Sprint(recovered)),
			slog.String("stack", string(debug.Stack())),
		)
		c.AbortWithStatus(http.StatusInternalServerError)
	})
}

func shouldLogAccess(path string, status int, duration time.Duration) bool {
	if path == "/healthz" && status < http.StatusInternalServerError {
		return false
	}
	if duration >= time.Duration(envInt("SLOW_REQUEST_MS", 500))*time.Millisecond {
		return true
	}
	if status >= http.StatusInternalServerError {
		return true
	}
	// Authorization denials and throttling are always worth a line: a burst
	// of either is how a broken permission check or an abusive client shows
	// up, and neither is visible in the ingress logs' route-free view.
	if status == http.StatusForbidden || status == http.StatusTooManyRequests {
		return true
	}
	if status >= http.StatusBadRequest {
		return envBool("ACCESS_LOG_4XX", false)
	}
	rate := envRate("ACCESS_LOG_SAMPLE_RATE", 0)
	return rate >= 1 || (rate > 0 && secureRandomFloat() < rate)
}

func incomingRequestID(value string) string {
	value = strings.TrimSpace(value)
	if value != "" && len(value) <= 128 && isSafeRequestID(value) {
		return value
	}
	var bytes [16]byte
	if _, err := rand.Read(bytes[:]); err == nil {
		return hex.EncodeToString(bytes[:])
	}
	// crypto/rand failure is exceptionally unlikely; retain a valid ID so
	// logging and client correlation still work in a degraded environment.
	return strconv.FormatInt(time.Now().UnixNano(), 16)
}

func isSafeRequestID(value string) bool {
	for _, r := range value {
		if r < 0x21 || r > 0x7e || strings.ContainsRune(`"'\\`, r) {
			return false
		}
	}
	return true
}

func envBool(key string, fallback bool) bool {
	value, err := strconv.ParseBool(strings.TrimSpace(os.Getenv(key)))
	if err != nil {
		return fallback
	}
	return value
}

func envInt(key string, fallback int) int {
	value, err := strconv.Atoi(strings.TrimSpace(os.Getenv(key)))
	if err != nil || value < 0 {
		return fallback
	}
	return value
}

func envRate(key string, fallback float64) float64 {
	value, err := strconv.ParseFloat(strings.TrimSpace(os.Getenv(key)), 64)
	if err != nil || math.IsNaN(value) || value < 0 || value > 1 {
		return fallback
	}
	return value
}

func secureRandomFloat() float64 {
	var bytes [8]byte
	if _, err := rand.Read(bytes[:]); err != nil {
		return 1
	}
	var value uint64
	for _, b := range bytes {
		value = (value << 8) | uint64(b)
	}
	return float64(value) / float64(^uint64(0))
}

// maxErrorLen bounds the error text copied into an access record. Wrapped
// errors can embed upstream response bodies.
const maxErrorLen = 2048

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
