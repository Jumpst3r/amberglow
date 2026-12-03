package tracing

import (
	"context"
	"encoding/binary"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/langchain-ai/langsmith-go"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/Jumpst3r/amberglow/backend/logging"
)

var ls *langsmith.Tracer

// enabled controls whether the initialized tracer is actively used at runtime.
// It is set to true during Init() when a tracer is successfully created and can
// be toggled at runtime via SetEnabled/IsEnabled without restarting the server.
var enabled atomic.Bool

// ragDetailCounter provides inexpensive deterministic sampling for the very
// high-cardinality retrieval spans. A single answer can otherwise export
// hundreds of spans containing full chunk text, which adds work directly to
// the request path without improving the answer.
var ragDetailCounter atomic.Uint64

// llmContentCounter samples prompt/completion payload capture independently
// from retrieval detail spans. Metadata tracing remains available when content
// capture is disabled.
var llmContentCounter atomic.Uint64

// invalidContentSampleOnce keeps the warning for a malformed
// TRACE_LLM_CONTENT_SAMPLE_EVERY value off the per-request path.
var invalidContentSampleOnce sync.Once

type ragDetailContextKey struct{}

// contentConsentContextKey carries the per-request consent decision.
type contentConsentContextKey struct{}

const tracerName = "techno-rag"

// IsEnabled reports whether LangSmith tracing is currently active.
func IsEnabled() bool {
	return enabled.Load()
}

// SetEnabled enables or disables LangSmith tracing at runtime.
// When disabled, all tracing functions return no-op implementations.
// Tracing can only be enabled when the tracer was successfully initialised
// (i.e. TRACE_TO_LANGSMITH=1 and LANGSMITH_API_KEY were set at startup).
func SetEnabled(v bool) {
	if v && ls == nil {
		logging.Warnf("tracing: cannot enable — tracer was not initialised at startup")
		return
	}
	enabled.Store(v)
	if v {
		logging.Infof("tracing: LangSmith tracing enabled")
	} else {
		logging.Infof("tracing: LangSmith tracing disabled")
	}
}

// Configured reports whether the LangSmith tracer was successfully initialised
// at startup (i.e. LANGSMITH_API_KEY was provided). When false, SetEnabled(true)
// is a no-op.
func Configured() bool {
	return ls != nil
}

// Init creates the LangSmith OTel tracer using the langsmith-go SDK.
// Tracing is only enabled when TRACE_TO_LANGSMITH=1.
func Init() {
	if os.Getenv("TRACE_TO_LANGSMITH") != "1" {
		logging.Infof("LangSmith tracing disabled (set TRACE_TO_LANGSMITH=1 to enable)")
		return
	}

	apiKey := os.Getenv("LANGSMITH_API_KEY")
	if apiKey == "" {
		logging.Warnf("LANGSMITH_API_KEY not set, tracing disabled")
		return
	}

	project := os.Getenv("LANGSMITH_PROJECT")
	if project == "" {
		project = "techno-rag"
	}

	var err error
	ls, err = langsmith.NewTracer(
		langsmith.WithAPIKey(apiKey),
		langsmith.WithProjectName(project),
		langsmith.WithServiceName(tracerName),
	)
	if err != nil {
		logging.Errorf("failed to initialize LangSmith tracer: %v", err)
		return
	}
	enabled.Store(true)
	logging.Infof("LangSmith tracing enabled (project=%s)", project)
}

// WithContentConsent records whether every account whose data this request or
// job touches has opted in to LLM content capture. Callers resolve that from
// stored per-account consent at the point where they know who is involved —
// the reader asking, and the owner of the library being searched.
//
// A context that never passed through here carries no consent, which reads as
// no: a code path that forgets to make the decision exports nothing rather
// than defaulting to export.
//
// accounts are the same accounts the consent was resolved for. They also
// decide whether the request is traced at all (see WithExportAccounts): only
// when every one of them is an admin. Passing none exports nothing.
func WithContentConsent(ctx context.Context, consented bool, accounts ...string) context.Context {
	ctx = WithExportAccounts(ctx, accounts...)
	return context.WithValue(ctx, contentConsentContextKey{}, consented)
}

// ContentConsent reports the consent decision carried by ctx.
func ContentConsent(ctx context.Context) bool {
	v, _ := ctx.Value(contentConsentContextKey{}).(bool)
	return v
}

// CaptureLLMContent reports whether prompt/completion bodies may be attached
// to the current trace.
//
// Content capture is opt-in by one of two routes, and neither is a default:
//
//   - the accounts involved have consented, recorded on ctx by
//     WithContentConsent — the normal route;
//   - TRACE_LLM_CONTENT=1, a deployment-wide operator override for debugging
//     that applies to every request, consented or not.
//
// An account that has switched on debug tracing gets full traces: every
// request, with no sampling. TRACE_LLM_CONTENT_SAMPLE_EVERY=N only thins out
// the operator override — it keeps the bodies for one trace out of N — and can
// never enable content export on its own. Sampling uses the trace ID so all
// LLM calls belonging to one request make the same decision.
func CaptureLLMContent(ctx context.Context) bool {
	if ContentConsent(ctx) {
		return true
	}
	if os.Getenv("TRACE_LLM_CONTENT") != "1" {
		return false
	}
	raw := os.Getenv("TRACE_LLM_CONTENT_SAMPLE_EVERY")
	if raw == "" {
		return true
	}
	every, err := strconv.ParseUint(raw, 10, 64)
	if err != nil {
		// The operator asked for content to be sampled but we cannot tell at
		// what rate, so export nothing rather than everything.
		invalidContentSampleOnce.Do(func() {
			logging.Ctx(ctx).Warnf("tracing: invalid TRACE_LLM_CONTENT_SAMPLE_EVERY=%q; LLM content capture disabled", raw)
		})
		return false
	}
	// 0 and 1 both mean "do not thin out" — the main flag already opted in.
	if every <= 1 {
		return true
	}
	if parent := trace.SpanContextFromContext(ctx); parent.IsValid() {
		traceID := parent.TraceID()
		return binary.BigEndian.Uint64(traceID[:8])%every == 0
	}
	return llmContentCounter.Add(1)%every == 0
}

// LLMContentAttr returns an LLM prompt/completion attribute only when content
// capture is enabled for the trace. The marker keeps sampled-out spans
// diagnosable without storing the underlying user/document text.
func LLMContentAttr(ctx context.Context, key, value string) attribute.KeyValue {
	if CaptureLLMContent(ctx) {
		return attribute.String(key, value)
	}
	return attribute.Bool("observability.content_captured", false)
}

// SensitiveAttr applies the same opt-in/sampling policy to non-LLM trace
// fields that may contain user queries, document names, or retrieved text.
func SensitiveAttr(ctx context.Context, key, value string) attribute.KeyValue {
	return LLMContentAttr(ctx, key, value)
}

// Shutdown flushes and closes the tracer.
func Shutdown(ctx context.Context) {
	if ls != nil {
		if err := ls.Shutdown(ctx); err != nil {
			logging.Ctx(ctx).Errorf("tracing: Shutdown error: %v", err)
		}
	}
}

// Tracer returns the OTel tracer for creating spans.
// Returns a no-op tracer when tracing is disabled or not configured.
func Tracer() trace.Tracer {
	if ls == nil || !enabled.Load() {
		return trace.NewNoopTracerProvider().Tracer(tracerName)
	}
	return gatedTracer{inner: ls.Tracer(tracerName)}
}

// TracerProvider returns the underlying OTel TracerProvider.
// Returns a no-op provider when tracing is disabled or not configured.
func TracerProvider() trace.TracerProvider {
	if ls == nil || !enabled.Load() {
		return trace.NewNoopTracerProvider()
	}
	return gatedProvider{inner: ls.TracerProvider()}
}

// WithRAGDetailSampling marks a pipeline context for detailed retrieval
// tracing. Aggregate spans remain enabled for every request. Full chunk-level
// spans are always exported for accounts with debug tracing on, and otherwise
// sampled at 1% by default and can be adjusted with
// TRACE_RAG_DETAIL_SAMPLE_EVERY (for example, 10 means one in ten requests;
// 0 disables detailed spans).
func WithRAGDetailSampling(ctx context.Context) context.Context {
	every := uint64(100)
	if raw := os.Getenv("TRACE_RAG_DETAIL_SAMPLE_EVERY"); raw != "" {
		if n, err := strconv.ParseUint(raw, 10, 64); err == nil {
			every = n
		} else {
			logging.Ctx(ctx).Warnf("tracing: invalid TRACE_RAG_DETAIL_SAMPLE_EVERY=%q; using %d", raw, every)
		}
	}
	if !IsEnabled() {
		return context.WithValue(ctx, ragDetailContextKey{}, false)
	}
	// Debug tracing is a full trace: consented requests always get the
	// chunk-level retrieval spans.
	if ContentConsent(ctx) {
		return context.WithValue(ctx, ragDetailContextKey{}, true)
	}
	if every == 0 {
		return context.WithValue(ctx, ragDetailContextKey{}, false)
	}
	sampled := ragDetailCounter.Add(1)%every == 0
	return context.WithValue(ctx, ragDetailContextKey{}, sampled)
}

// RAGDetailTracing reports whether the current pipeline should export the
// expensive source-level tracing spans.
func RAGDetailTracing(ctx context.Context) bool {
	v, _ := ctx.Value(ragDetailContextKey{}).(bool)
	return v
}

// ForceFlush forces the tracer to export all pending spans immediately.
func ForceFlush() {
	if ls == nil {
		return
	}
	// The langsmith.Tracer wraps an *sdktrace.TracerProvider with a batch
	// exporter; its ForceFlush exports pending spans without shutting down.
	type flusher interface {
		ForceFlush(ctx context.Context) error
	}
	if f, ok := ls.TracerProvider().(flusher); ok {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := f.ForceFlush(ctx); err != nil {
			logging.Ctx(ctx).Errorf("tracing: ForceFlush error: %v", err)
		}
	}
}

// TracedHTTPClient returns an *http.Client for a model API, tracing each call
// (see modelTraceTransport). apiName is the API's aiprovider name ("openai",
// "azure-openai"); spans carry it as gen_ai.system, with "-" as "_".
func TracedHTTPClient(apiName string) *http.Client {
	system := strings.ReplaceAll(apiName, "-", "_")
	if system == "" {
		system = "openai"
	}
	return &http.Client{
		Transport: &modelTraceTransport{
			base:   http.DefaultTransport,
			system: system,
		},
	}
}
