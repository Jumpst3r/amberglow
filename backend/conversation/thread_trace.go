package conversation

import (
	"context"

	"go.opentelemetry.io/otel/attribute"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
)

type threadKey struct{}

// threadRoot resolves the thread a follow-up belongs to: the first turn of
// the conversation that parentID names, which is the id the reader sees in
// the conversation's address. parentID may name the first turn or any
// follow-up; only email's conversations are read. A first turn (no parentID)
// has no root yet and yields "". A parent that cannot be resolved (another
// account's, not saved, or a failed read) is kept as given, which is what the
// thread was named by before roots were resolved.
func threadRoot(ctx context.Context, email, parentID string) string {
	if parentID == "" {
		return ""
	}
	root, err := db.ConversationThreadRoot(parentID, email)
	if err != nil {
		logging.Ctx(ctx).Warnf("[conversation] resolving the thread of %s failed: %v", parentID, err)
		return parentID
	}
	if root == "" {
		return parentID
	}
	return root
}

// withThread records the thread a question belongs to: the first turn of
// the conversation it follows up (threadRoot), or none for a first turn,
// whose own id then names the thread.
func withThread(ctx context.Context, root string) context.Context {
	if root == "" {
		return ctx
	}
	return context.WithValue(ctx, threadKey{}, root)
}

// threadID is the thread a turn belongs to: the root withThread recorded, or
// the turn's own id when it starts the thread.
func threadID(ctx context.Context, turnID string) string {
	if thread, _ := ctx.Value(threadKey{}).(string); thread != "" {
		return thread
	}
	return turnID
}

// conversationAttrs names a turn on its pipeline's root span. conversation.id
// is the thread (the conversation the reader sees in the address bar, the
// same for every turn of a chat), conversation.turn_id is this turn's own
// saved row, and langsmith.metadata.thread_id is the metadata key LangSmith
// groups traces into threads by. For a first turn all three are turnID.
func conversationAttrs(ctx context.Context, turnID string) []attribute.KeyValue {
	thread := threadID(ctx, turnID)
	return []attribute.KeyValue{
		attribute.String("conversation.id", thread),
		attribute.String("conversation.turn_id", turnID),
		attribute.String("langsmith.metadata.thread_id", thread),
	}
}
