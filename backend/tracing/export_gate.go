package tracing

import (
	"context"
	"sync/atomic"

	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/embedded"
)

// LangSmith runs in the United States. Only the operator's own activity is
// traced there: a span is exported only when every account a request or job
// touches is an admin (the reader asking, and the owner of the library being
// read). Everyone else's requests produce no spans at all, not even metadata,
// so no other account's data leaves for LangSmith. The Privacy Policy says so.
//
// The decision rides on the context, set by WithContentConsent at the point
// where a handler or job knows who is involved. A context that never passed
// through there carries no decision, which reads as "do not export": a code
// path that forgets exports nothing.

type exportAllowedContextKey struct{}

var adminCheck atomic.Pointer[func(string) bool]

// SetAdminCheck installs the test for "this account is an admin". Until it is
// called no account is one, so nothing is exported.
func SetAdminCheck(isAdmin func(accountID string) bool) {
	adminCheck.Store(&isAdmin)
}

func allAdmins(accounts []string) bool {
	check := adminCheck.Load()
	if check == nil || len(accounts) == 0 {
		return false
	}
	for _, a := range accounts {
		if a == "" || !(*check)(a) {
			return false
		}
	}
	return true
}

// WithExportAccounts records on ctx whether its spans may be exported, which
// they may only when every one of accounts is an admin.
func WithExportAccounts(ctx context.Context, accounts ...string) context.Context {
	return context.WithValue(ctx, exportAllowedContextKey{}, allAdmins(accounts))
}

// ExportAllowed reports the export decision carried by ctx.
func ExportAllowed(ctx context.Context) bool {
	v, _ := ctx.Value(exportAllowedContextKey{}).(bool)
	return v
}

var noopTracer = trace.NewNoopTracerProvider().Tracer(tracerName)

// gatedProvider and gatedTracer hand out real spans only for contexts that
// ExportAllowed admits, and no-op spans (which keep the parent's span context,
// so nothing below them records either) for every other.
type gatedProvider struct {
	embedded.TracerProvider
	inner trace.TracerProvider
}

func (p gatedProvider) Tracer(name string, opts ...trace.TracerOption) trace.Tracer {
	return gatedTracer{inner: p.inner.Tracer(name, opts...)}
}

type gatedTracer struct {
	embedded.Tracer
	inner trace.Tracer
}

func (t gatedTracer) Start(ctx context.Context, name string, opts ...trace.SpanStartOption) (context.Context, trace.Span) {
	if !ExportAllowed(ctx) {
		return noopTracer.Start(ctx, name, opts...)
	}
	return t.inner.Start(ctx, name, opts...)
}
