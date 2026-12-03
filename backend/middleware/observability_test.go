package middleware

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/logging"
)

func TestRequestLoggerAddsAndPropagatesRequestID(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(RequestLogger())
	r.GET("/test", func(c *gin.Context) {
		if got := logging.RequestID(c.Request.Context()); got != "client-request" {
			t.Fatalf("request ID in context = %q", got)
		}
		c.Status(http.StatusNoContent)
	})

	req := httptest.NewRequest(http.MethodGet, "/test", nil)
	req.Header.Set(RequestIDHeader, "client-request")
	res := httptest.NewRecorder()
	r.ServeHTTP(res, req)

	if got := res.Header().Get(RequestIDHeader); got != "client-request" {
		t.Fatalf("response request ID = %q", got)
	}
}

func TestRequestLoggerSuppressesHealthChecks(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(RequestLogger())
	r.GET("/healthz", func(c *gin.Context) { c.Status(http.StatusOK) })

	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	res := httptest.NewRecorder()
	r.ServeHTTP(res, req)

	if res.Code != http.StatusOK {
		t.Fatalf("health status = %d", res.Code)
	}
}

func TestShouldLogAccessKeepsFailuresAndSlowRequests(t *testing.T) {
	t.Setenv("ACCESS_LOG_SAMPLE_RATE", "0")
	t.Setenv("ACCESS_LOG_4XX", "false")
	t.Setenv("SLOW_REQUEST_MS", "500")

	if shouldLogAccess("/healthz", http.StatusOK, time.Millisecond) {
		t.Fatal("healthy probes should be suppressed")
	}
	if !shouldLogAccess("/healthz", http.StatusInternalServerError, time.Millisecond) {
		t.Fatal("failed health probes should be logged")
	}
	if !shouldLogAccess("/api/test", http.StatusOK, time.Second) {
		t.Fatal("slow requests should be logged")
	}
	if shouldLogAccess("/api/test", http.StatusOK, time.Millisecond) {
		t.Fatal("unsampled successful requests should be suppressed")
	}
}

func TestShouldLogAccessAlwaysKeepsDenialsAndThrottling(t *testing.T) {
	t.Setenv("ACCESS_LOG_4XX", "false")
	t.Setenv("SLOW_REQUEST_MS", "10000")
	for _, code := range []int{http.StatusForbidden, http.StatusTooManyRequests, http.StatusInternalServerError} {
		if !shouldLogAccess("/api/x", code, time.Millisecond) {
			t.Errorf("status %d should always be logged", code)
		}
	}
	if shouldLogAccess("/api/x", http.StatusNotFound, time.Millisecond) {
		t.Error("404 should follow ACCESS_LOG_4XX")
	}
}

func TestRequestLoggerReportsGinErrors(t *testing.T) {
	gin.SetMode(gin.TestMode)
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	r := gin.New()
	r.Use(RequestLogger())
	r.GET("/fail", func(c *gin.Context) {
		_ = c.Error(errors.New("db: connection refused"))
		c.Status(http.StatusInternalServerError)
	})
	r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/fail", nil))

	var rec map[string]any
	if err := json.Unmarshal(buf.Bytes(), &rec); err != nil {
		t.Fatalf("decode %q: %v", buf.String(), err)
	}
	if rec["level"] != "ERROR" || rec["route"] != "/fail" {
		t.Fatalf("record = %v", rec)
	}
	if e, _ := rec["error"].(string); !strings.Contains(e, "connection refused") {
		t.Fatalf("error text missing: %v", rec)
	}
}
