package logging

import (
	"context"
	"fmt"
	"log/slog"
	"runtime/debug"
	"time"
)

// Recover logs a recovered panic as one structured record and swallows it.
// It must be deferred directly — `defer logging.Recover(ctx, "name")` — since
// recover only works in the deferred function itself.
//
// Use it at the top of every goroutine that is not an HTTP handler: Gin's
// recovery middleware only covers request goroutines, and an unrecovered
// panic anywhere else takes the whole process — every in-flight request and
// job with it — down with only a plain-text trace on stderr.
func Recover(ctx context.Context, name string) {
	if r := recover(); r != nil {
		LogPanic(ctx, name, r)
	}
}

// LogPanic records a recovered panic value with its stack. It is for callers
// that call recover() themselves because they must also act on the panic,
// e.g. failing the job that caused it.
func LogPanic(ctx context.Context, name string, recovered any) {
	if ctx == nil {
		ctx = context.Background()
	}
	slog.ErrorContext(ctx, "panic recovered",
		slog.String("event", "panic.recovered"),
		slog.String("goroutine", name),
		slog.String("panic", fmt.Sprint(recovered)),
		slog.String("stack", string(debug.Stack())),
	)
}

// Go runs fn on a new goroutine with panic recovery.
func Go(name string, fn func()) {
	go func() {
		defer Recover(context.Background(), name)
		fn()
	}()
}

// restartDelay is how long GoForever waits before restarting a panicked loop:
// long enough that a deterministic panic does not spin a core, short enough
// that a transient one costs little.
var restartDelay = 5 * time.Second

// GoForever runs a long-lived loop on a new goroutine and restarts it after a
// panic. Without it, a panic in a worker loop is either fatal to the process
// or — if merely recovered — silently stops that worker for good. A loop that
// returns normally is not restarted.
func GoForever(name string, fn func()) {
	go func() {
		for {
			if !runRecovered(name, fn) {
				return
			}
			slog.Warn("restarting goroutine after panic",
				slog.String("event", "goroutine.restart"),
				slog.String("goroutine", name),
				slog.Duration("delay", restartDelay),
			)
			time.Sleep(restartDelay)
		}
	}()
}

// runRecovered runs fn and reports whether it panicked.
func runRecovered(name string, fn func()) (panicked bool) {
	defer func() {
		if r := recover(); r != nil {
			LogPanic(context.Background(), name, r)
			panicked = true
		}
	}()
	fn()
	return false
}
