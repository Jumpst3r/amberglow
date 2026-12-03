package tracing

import (
	"context"
	"testing"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

// Only requests in which every account involved is an admin are traced; any
// other account's request, or one that never recorded who is involved,
// produces no exported span.
func TestExportOnlyForAdminAccounts(t *testing.T) {
	SetAdminCheck(func(id string) bool { return id == "admin@example.test" })
	t.Cleanup(func() { adminCheck.Store(nil) })

	rec := tracetest.NewSpanRecorder()
	tp := gatedProvider{inner: sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))}
	tr := tp.Tracer("test")

	cases := []struct {
		name string
		ctx  context.Context
		want bool
	}{
		{"admin alone", WithContentConsent(context.Background(), false, "admin@example.test"), true},
		{"admin reading a user's library", WithContentConsent(context.Background(), true, "admin@example.test", "user@example.test"), false},
		{"user", WithContentConsent(context.Background(), true, "user@example.test"), false},
		{"no accounts", WithContentConsent(context.Background(), true), false},
		{"no decision", context.Background(), false},
		{"unattributed account", WithContentConsent(context.Background(), true, "admin@example.test", ""), false},
	}
	for _, tc := range cases {
		before := len(rec.Ended())
		ctx, span := tr.Start(tc.ctx, tc.name)
		_, child := tr.Start(ctx, tc.name+"/child")
		child.End()
		span.End()
		got := len(rec.Ended()) - before
		if tc.want && got != 2 {
			t.Errorf("%s: exported %d spans, want 2", tc.name, got)
		}
		if !tc.want && got != 0 {
			t.Errorf("%s: exported %d spans, want none", tc.name, got)
		}
	}
}

// Without an admin check installed, nobody is an admin.
func TestNoAdminCheckExportsNothing(t *testing.T) {
	adminCheck.Store(nil)
	if ExportAllowed(WithContentConsent(context.Background(), true, "anyone@example.test")) {
		t.Fatal("export allowed without an admin check")
	}
}
