package logging

import (
	"context"
	"log/slog"

	"go.opentelemetry.io/otel/trace"
)

// contextHandler decorates records with the correlation fields carried on the
// context they were logged with: request_id, trace_id/span_id, job_id/job_type
// and user_ref. Callers therefore only need to pass the context — via
// slog.*Context or logging.Ctx(ctx) — never to repeat the ids by hand.
type contextHandler struct {
	inner slog.Handler
}

func (h *contextHandler) Enabled(ctx context.Context, l slog.Level) bool {
	return h.inner.Enabled(ctx, l)
}

func (h *contextHandler) Handle(ctx context.Context, r slog.Record) error {
	if ctx != nil {
		r.AddAttrs(contextAttrs(ctx)...)
	}
	return h.inner.Handle(ctx, r)
}

func (h *contextHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &contextHandler{inner: h.inner.WithAttrs(attrs)}
}

func (h *contextHandler) WithGroup(name string) slog.Handler {
	return &contextHandler{inner: h.inner.WithGroup(name)}
}

func contextAttrs(ctx context.Context) []slog.Attr {
	var attrs []slog.Attr
	if id := RequestID(ctx); id != "" {
		attrs = append(attrs, slog.String("request_id", id))
	}
	if sc := trace.SpanContextFromContext(ctx); sc.IsValid() {
		attrs = append(attrs,
			slog.String("trace_id", sc.TraceID().String()),
			slog.String("span_id", sc.SpanID().String()),
		)
	}
	if j, ok := ctx.Value(jobKey{}).(jobInfo); ok && j.id != "" {
		attrs = append(attrs, slog.String("job_id", j.id))
		if j.kind != "" {
			attrs = append(attrs, slog.String("job_type", j.kind))
		}
	}
	if u := UserRef(ctx); u != "" {
		attrs = append(attrs, slog.String("user_ref", u))
	}
	return attrs
}
