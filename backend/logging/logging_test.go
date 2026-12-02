package logging

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"log/slog"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// capture installs the real handler stack over a buffer and returns a
// function that decodes every record written so far.
func capture(t *testing.T, logLevel string) func() []map[string]any {
	t.Helper()
	t.Setenv("LOG_LEVEL", logLevel)
	var mu sync.Mutex
	var buf bytes.Buffer
	prev := slog.Default()
	initWith(lockedWriter{&mu, &buf}, "test")
	t.Cleanup(func() {
		slog.SetDefault(prev)
		log.SetOutput(os.Stderr)
	})
	return func() []map[string]any {
		mu.Lock()
		defer mu.Unlock()
		var out []map[string]any
		for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
			if line == "" {
				continue
			}
			var m map[string]any
			if err := json.Unmarshal([]byte(line), &m); err != nil {
				t.Fatalf("non-JSON log line %q: %v", line, err)
			}
			out = append(out, m)
		}
		return out
	}
}

type lockedWriter struct {
	mu  *sync.Mutex
	buf *bytes.Buffer
}

func (w lockedWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.Write(p)
}

func TestStdlibBridgeInfersLevelAndSurvivesWarnThreshold(t *testing.T) {
	records := capture(t, "warn")

	log.Printf("[worker] starting 2 ingestion pipeline(s)")
	log.Printf("[pipeline-1] [job abc] extraction failed: boom")
	log.Printf("WARNING: LANGSMITH_API_KEY not set, tracing disabled")

	got := records()
	if len(got) != 2 {
		t.Fatalf("want the INFO line filtered and 2 kept, got %d: %v", len(got), got)
	}
	if got[0]["level"] != "ERROR" || got[0]["component"] != "pipeline" {
		t.Fatalf("error line = %v", got[0])
	}
	if got[1]["level"] != "WARN" {
		t.Fatalf("warning line = %v", got[1])
	}
	if got[0]["service"] != "test" || got[0]["logger"] != "stdlib" {
		t.Fatalf("missing service/logger fields: %v", got[0])
	}
}

func TestContextFieldsAreStamped(t *testing.T) {
	records := capture(t, "debug")

	ctx := WithRequestID(context.Background(), "req-1")
	ctx = WithJob(ctx, "job-9", "pdf")
	ctx = WithUser(ctx, "Someone@Example.org")
	Ctx(ctx).Errorf("[enrich job-9] crossref lookup: %v", errors.New("dial tcp: refused"))
	slog.InfoContext(ctx, "plain slog record")

	got := records()
	if len(got) != 2 {
		t.Fatalf("want 2 records, got %v", got)
	}
	for _, r := range got {
		if r["request_id"] != "req-1" || r["job_id"] != "job-9" || r["job_type"] != "pdf" {
			t.Fatalf("missing correlation fields: %v", r)
		}
		ref, _ := r["user_ref"].(string)
		if !strings.HasPrefix(ref, "u#") || strings.Contains(ref, "example") {
			t.Fatalf("user_ref must be a reference, not the key: %q", ref)
		}
	}
	first := got[0]
	if first["level"] != "ERROR" || first["error"] != "dial tcp: refused" || first["component"] != "enrich" {
		t.Fatalf("Errorf record = %v", first)
	}
	if src, _ := first["source"].(string); !strings.HasPrefix(src, "logging/logging_test.go:") {
		t.Fatalf("source should point at the caller, got %q", src)
	}
}

func TestLevelFiltering(t *testing.T) {
	records := capture(t, "info")
	Debugf("hidden")
	Infof("shown")
	if got := records(); len(got) != 1 || got[0]["msg"] != "shown" {
		t.Fatalf("got %v", got)
	}
}

func TestCancelledErrorsAreFlagged(t *testing.T) {
	records := capture(t, "info")
	Warnf("upstream: %v", context.Canceled)
	got := records()
	if len(got) != 1 || got[0]["error_cancelled"] != true || got[0]["level"] != "WARN" {
		t.Fatalf("got %v", got)
	}
}

func TestComponent(t *testing.T) {
	cases := map[string]string{
		"[pipeline-3] claim: EOF":           "pipeline",
		"[job abc] extracted 3 items":       "job",
		"tracing: ForceFlush error: x":      "tracing",
		"LLM: deployment rejected":          "llm",
		"user autofile accept doc1: oops":   "",
		"[ ] odd":                           "",
		"plain message with no tag":         "",
		"backfill-metadata: done 3/4":       "backfill-metadata",
		"https://example.org: not a prefix": "",
	}
	for in, want := range cases {
		if got := Component(in); got != want {
			t.Errorf("Component(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestInferLevel(t *testing.T) {
	cases := map[string]slog.Level{
		"[maintenance] reclaimed 2 stale items":    slog.LevelInfo,
		"delete work item x: connection refused":   slog.LevelError,
		"invalid AZURE_COHERE_MAX_ATTEMPTS, using": slog.LevelWarn,
		"debug: chunk sizes":                       slog.LevelDebug,
	}
	for in, want := range cases {
		if got := InferLevel(in); got != want {
			t.Errorf("InferLevel(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestRecoverLogsPanic(t *testing.T) {
	records := capture(t, "info")
	done := make(chan struct{})
	Go("test-goroutine", func() {
		defer close(done)
		panic("kaboom")
	})
	<-done
	// The deferred Recover runs after close(done); give it a moment.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if got := records(); len(got) == 1 {
			r := got[0]
			if r["event"] != "panic.recovered" || r["panic"] != "kaboom" || r["goroutine"] != "test-goroutine" {
				t.Fatalf("panic record = %v", r)
			}
			if s, _ := r["stack"].(string); !strings.Contains(s, "goroutine") {
				t.Fatalf("missing stack: %v", r)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("no panic record")
}

func TestGoForeverRestartsAfterPanic(t *testing.T) {
	capture(t, "error")
	prev := restartDelay
	restartDelay = time.Millisecond
	t.Cleanup(func() { restartDelay = prev })

	var mu sync.Mutex
	runs := 0
	done := make(chan struct{})
	GoForever("loop", func() {
		mu.Lock()
		runs++
		n := runs
		mu.Unlock()
		if n < 3 {
			panic("again")
		}
		close(done)
	})
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("loop was not restarted")
	}
}
