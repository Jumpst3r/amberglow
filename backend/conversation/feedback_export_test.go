package conversation

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"go.opentelemetry.io/otel/trace"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/middleware"
	"github.com/Jumpst3r/amberglow/backend/tracing"
)

// An answer that was not exported keeps no LangSmith run id.
func TestLangsmithRunIDOnlyForExportedAnswers(t *testing.T) {
	sc := trace.NewSpanContext(trace.SpanContextConfig{
		TraceID: trace.TraceID{1}, SpanID: trace.SpanID{0xab, 0xcd, 1, 2, 3, 4, 5, 6}, TraceFlags: trace.FlagsSampled,
	})
	span := trace.SpanFromContext(trace.ContextWithSpanContext(context.Background(), sc))

	tracing.SetAdminCheck(func(a string) bool { return a == "admin@example.com" })
	t.Cleanup(func() { tracing.SetAdminCheck(func(string) bool { return false }) })

	if id := langsmithRunID(tracing.WithExportAccounts(context.Background(), "reader@example.com"), span); id != "" {
		t.Fatalf("run id %q for an answer that was not exported", id)
	}
	if id := langsmithRunID(context.Background(), span); id != "" {
		t.Fatalf("run id %q with no export decision", id)
	}
	if id := langsmithRunID(tracing.WithExportAccounts(context.Background(), "admin@example.com"), span); id != "00000000-0000-0000-abcd-010203040506" {
		t.Fatalf("run id %q for an exported answer", id)
	}
}

// A rating is forwarded to LangSmith only for the operator's own answers,
// even when an older row carries a run id.
func TestRatingsOfOtherAccountsStayHere(t *testing.T) {
	requireReuseTestDB(t)
	tracing.SetAdminCheck(func(a string) bool { return a == "fb-admin@example.com" })
	t.Cleanup(func() { tracing.SetAdminCheck(func(string) bool { return false }) })
	sent := 0
	sendFeedback = func(context.Context, string, string, float64, string) error { sent++; return nil }
	t.Cleanup(func() { sendFeedback = sendLangSmithFeedback })

	rate := func(owner string) int {
		t.Helper()
		id := uuid.NewString()
		if err := db.InsertConversation(&db.Conversation{ID: id, UserEmail: owner, Query: "q", TraceID: "00000000-0000-0000-abcd-010203040506"}); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.DB.Exec(`DELETE FROM conversations WHERE id = $1`, id) })
		gin.SetMode(gin.TestMode)
		r := gin.New()
		r.Use(func(c *gin.Context) { c.Set("user", &middleware.UserClaims{Email: owner}); c.Next() })
		r.POST("/conversation/:id/feedback", feedbackHandler)
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/conversation/"+id+"/feedback", strings.NewReader(`{"score":"good"}`))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, req)
		return w.Code
	}
	if code := rate("fb-reader@example.com"); code != http.StatusOK || sent != 0 {
		t.Fatalf("reader's rating: %d, sent %d; want 200 and none sent", code, sent)
	}
	if code := rate("fb-admin@example.com"); code != http.StatusOK || sent != 1 {
		t.Fatalf("operator's rating: %d, sent %d; want 200 and one sent", code, sent)
	}
}
