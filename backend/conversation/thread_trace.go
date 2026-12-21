package conversation

import (
	"context"

	"go.opentelemetry.io/otel/attribute"
)

type threadKey struct{}

// withThread records the thread a question belongs to: the conversation it
// follows up (a follow-up names its thread's first turn), or none for a
// first turn, whose own id then names the thread.
func withThread(ctx context.Context, parentID string) context.Context {
	if parentID == "" {
		return ctx
	}
	return context.WithValue(ctx, threadKey{}, parentID)
}

// threadAttr names the thread on a pipeline's root span under the metadata
// key LangSmith groups traces into threads by, so every turn of a chat reads
// as one thread. id is this turn's conversation id.
func threadAttr(ctx context.Context, id string) attribute.KeyValue {
	thread, _ := ctx.Value(threadKey{}).(string)
	if thread == "" {
		thread = id
	}
	return attribute.String("langsmith.metadata.thread_id", thread)
}
