package secevent

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/logsafe"
)

func capture(t *testing.T) (*bytes.Buffer, *[]db.SecurityEvent) {
	t.Helper()
	var buf bytes.Buffer
	prevLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
	var stored []db.SecurityEvent
	prevInsert := insert
	insert = func(e db.SecurityEvent) error { stored = append(stored, e); return nil }
	t.Cleanup(func() { slog.SetDefault(prevLogger); insert = prevInsert })
	return &buf, &stored
}

func testContext(t *testing.T) *gin.Context {
	t.Helper()
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	req := httptest.NewRequest("GET", "/api/auth/logout", nil)
	req.RemoteAddr = "198.51.100.23:4711"
	req.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux x86_64) "+strings.Repeat("x", 400))
	req = req.WithContext(logging.WithRequestID(req.Context(), "req-123"))
	c.Request = req
	return c
}

// Neither the log line nor the stored row may carry the account key: keys
// are email addresses and GitHub logins for older accounts.
func TestRecordHidesAccountKeys(t *testing.T) {
	buf, stored := capture(t)
	const subject = "Alice@Example.org"
	const admin = "admin-login"

	Record(testContext(t), Event{
		Type:     AccountClosed,
		Subject:  subject,
		Actor:    admin,
		Provider: "github",
		Target:   "share-1",
		Reason:   "self_service",
		Detail:   map[string]any{"n": 2},
	})

	out := buf.String()
	if strings.Contains(strings.ToLower(out), "alice@example.org") || strings.Contains(out, admin+`"`) {
		t.Fatalf("log line carries an account key: %s", out)
	}
	var rec map[string]any
	if err := json.Unmarshal(buf.Bytes(), &rec); err != nil {
		t.Fatalf("log line is not JSON: %v", err)
	}
	for key, want := range map[string]string{
		"level":       "INFO",
		"event":       AccountClosed,
		"component":   "security",
		"outcome":     Success,
		"subject_ref": logsafe.User(subject),
		"actor_ref":   logsafe.User(admin),
		"provider":    "github",
		"target":      "share-1",
		"reason":      "self_service",
		"client_ip":   "198.51.100.23",
	} {
		if rec[key] != want {
			t.Errorf("log %s = %v, want %q", key, rec[key], want)
		}
	}

	if len(*stored) != 1 {
		t.Fatalf("stored %d events, want 1", len(*stored))
	}
	e := (*stored)[0]
	if e.SubjectRef != logsafe.User(subject) || e.ActorRef != logsafe.User(admin) {
		t.Errorf("stored refs = %q / %q", e.SubjectRef, e.ActorRef)
	}
	if e.ClientIP != "198.51.100.23" {
		t.Errorf("stored client_ip = %q, want the full address", e.ClientIP)
	}
	if e.RequestID != "req-123" {
		t.Errorf("stored request_id = %q", e.RequestID)
	}
	if len(e.UserAgent) != maxUserAgent {
		t.Errorf("stored user agent is %d bytes, want it cut to %d", len(e.UserAgent), maxUserAgent)
	}
	if string(e.Detail) != `{"n":2}` {
		t.Errorf("stored detail = %s", e.Detail)
	}
}

func TestRecordDefaultsActorAndWarnsOnFailure(t *testing.T) {
	buf, stored := capture(t)
	Record(testContext(t), Event{Type: SignIn, Outcome: Failure, Subject: "bob", Reason: "state_invalid"})
	if !strings.Contains(buf.String(), `"level":"WARN"`) {
		t.Errorf("a failure should log at WARN: %s", buf.String())
	}
	if e := (*stored)[0]; e.ActorRef != e.SubjectRef || e.SubjectRef != logsafe.User("bob") {
		t.Errorf("actor should default to the subject: %+v", e)
	}
}

// An event about an unknown account (a forged callback) has no refs at all,
// rather than the "-" logsafe.User gives an empty key; with no request there
// is no address either.
func TestRecordWithoutAccount(t *testing.T) {
	_, stored := capture(t)
	Record(nil, Event{Type: SignIn, Outcome: Failure, Reason: "state_invalid"})
	if e := (*stored)[0]; e.SubjectRef != "" || e.ActorRef != "" || e.ClientIP != "" {
		t.Errorf("want empty refs and address, got %+v", e)
	}
}

func TestRetentionDays(t *testing.T) {
	t.Setenv("SECURITY_EVENT_RETENTION_DAYS", "")
	if RetentionDays() != 365 {
		t.Errorf("default retention = %d", RetentionDays())
	}
	t.Setenv("SECURITY_EVENT_RETENTION_DAYS", "90")
	if RetentionDays() != 90 {
		t.Errorf("retention = %d, want 90", RetentionDays())
	}
	t.Setenv("SECURITY_EVENT_RETENTION_DAYS", "-3")
	if RetentionDays() != 365 {
		t.Errorf("a negative value should fall back to the default")
	}
}
