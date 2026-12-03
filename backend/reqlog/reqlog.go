// Package reqlog carries an optional logging tag on a context so that upstream
// API clients (OpenCitations, OpenAlex, …) can log the exact requests they make
// on behalf of a particular operation. Requests made under an untagged context
// are not logged, keeping the noise scoped to the callers that opt in.
//
// Tags are free text and end up in shared logs: callers pass user identifiers
// through logsafe.User rather than verbatim.
package reqlog

import (
	"context"
	"log/slog"
)

type ctxKey struct{}

// WithTag returns a copy of ctx marked so that upstream requests made under it
// are logged with the given tag (e.g. "refetch-metadata doc=… doi=…").
func WithTag(ctx context.Context, tag string) context.Context {
	if tag == "" {
		return ctx
	}
	return context.WithValue(ctx, ctxKey{}, tag)
}

// LogRequest logs an outgoing upstream request when ctx carries a tag set via
// WithTag. method and url describe the exact request being made. It is a no-op
// for untagged contexts. The record goes through the context-aware handler,
// so it carries the request_id/job_id of the operation that made it.
func LogRequest(ctx context.Context, method, url string) {
	if tag, ok := ctx.Value(ctxKey{}).(string); ok && tag != "" {
		slog.InfoContext(ctx, "["+tag+"] → "+method+" "+url,
			slog.String("event", "upstream.request"),
			slog.String("component", "reqlog"),
			slog.String("tag", tag),
			slog.String("method", method),
			slog.String("url", url),
		)
	}
}
