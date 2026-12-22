package conversation

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/google/uuid"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/Jumpst3r/amberglow/backend/db"
)

// spanAttrs records conversationAttrs on a span and returns what was exported.
func spanAttrs(t *testing.T, ctx context.Context, turnID string) map[string]string {
	t.Helper()
	exporter := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
	_, span := tp.Tracer("test").Start(ctx, "rag.pipeline")
	span.SetAttributes(conversationAttrs(ctx, turnID)...)
	span.End()
	stubs := exporter.GetSpans()
	if len(stubs) != 1 {
		t.Fatalf("spans = %d", len(stubs))
	}
	out := map[string]string{}
	for _, a := range stubs[0].Attributes {
		out[string(a.Key)] = a.Value.AsString()
	}
	return out
}

// A first turn names the thread by its own id.
func TestConversationAttrsFirstTurn(t *testing.T) {
	got := spanAttrs(t, withThread(context.Background(), ""), "turn-1")
	for _, key := range []string{"conversation.id", "conversation.turn_id", "langsmith.metadata.thread_id"} {
		if got[key] != "turn-1" {
			t.Errorf("%s = %q, want turn-1", key, got[key])
		}
	}
}

// A follow-up keeps its own id as the turn and names the thread by its root,
// the conversation the reader sees in the address bar.
func TestConversationAttrsFollowUp(t *testing.T) {
	got := spanAttrs(t, withThread(context.Background(), "root-1"), "turn-3")
	want := map[string]string{
		"conversation.id":              "root-1",
		"conversation.turn_id":         "turn-3",
		"langsmith.metadata.thread_id": "root-1",
	}
	for key, w := range want {
		if got[key] != w {
			t.Errorf("%s = %q, want %q", key, got[key], w)
		}
	}
}

func TestThreadRootWithoutParent(t *testing.T) {
	if got := threadRoot(context.Background(), "reader@example.com", ""); got != "" {
		t.Errorf("root of a first turn = %q, want none", got)
	}
}

// A follow-up of a follow-up belongs to the first turn's thread; a parent the
// reader does not own is kept as given and reads nothing of the other account.
func TestThreadRootResolvesFirstTurn(t *testing.T) {
	requireReuseTestDB(t)
	owner, other := "thread-trace-owner@example.com", "thread-trace-other@example.com"
	t.Cleanup(func() {
		db.DB.Exec(`DELETE FROM conversations WHERE user_email IN ($1, $2)`, owner, other)
	})
	insert := func(email, parent string) string {
		t.Helper()
		id := uuid.NewString()
		c := &db.Conversation{ID: id, UserEmail: email, Query: "q", Sources: json.RawMessage(`[]`), ParentConversationID: parent}
		if err := db.InsertConversation(c); err != nil {
			t.Fatal(err)
		}
		return id
	}
	root := insert(owner, "")
	second := insert(owner, root)

	if got := threadRoot(context.Background(), owner, root); got != root {
		t.Errorf("thread of the first turn = %q, want %q", got, root)
	}
	if got := threadRoot(context.Background(), owner, second); got != root {
		t.Errorf("thread of a follow-up = %q, want its first turn %q", got, root)
	}
	if got := threadRoot(context.Background(), other, second); got != second {
		t.Errorf("another account's parent = %q, want it kept as given", got)
	}
}
