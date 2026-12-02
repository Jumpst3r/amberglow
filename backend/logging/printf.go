package logging

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"runtime"
	"strings"
	"time"
)

// Logger is a context-bound printf-style logger. Ctx(ctx).Errorf(...) logs
// like Errorf, with the request/job/user correlation fields carried on ctx.
type Logger struct {
	ctx context.Context
}

// Ctx returns a Logger bound to ctx. A nil ctx is treated as Background.
func Ctx(ctx context.Context) Logger {
	if ctx == nil {
		ctx = context.Background()
	}
	return Logger{ctx: ctx}
}

func (l Logger) Debugf(format string, args ...any) { logf(l.ctx, slog.LevelDebug, format, args) }
func (l Logger) Infof(format string, args ...any)  { logf(l.ctx, slog.LevelInfo, format, args) }
func (l Logger) Warnf(format string, args ...any)  { logf(l.ctx, slog.LevelWarn, format, args) }
func (l Logger) Errorf(format string, args ...any) { logf(l.ctx, slog.LevelError, format, args) }

// Debugf logs a formatted message at DEBUG.
func Debugf(format string, args ...any) { logf(context.Background(), slog.LevelDebug, format, args) }

// Infof logs a formatted message at INFO.
func Infof(format string, args ...any) { logf(context.Background(), slog.LevelInfo, format, args) }

// Warnf logs a formatted message at WARN.
func Warnf(format string, args ...any) { logf(context.Background(), slog.LevelWarn, format, args) }

// Errorf logs a formatted message at ERROR.
func Errorf(format string, args ...any) { logf(context.Background(), slog.LevelError, format, args) }

// Fatalf logs at ERROR with event=process.fatal and exits with status 1. It
// replaces log.Fatalf so a startup failure is a structured, queryable record
// rather than a bare line on stderr.
func Fatalf(format string, args ...any) {
	logf(context.Background(), slog.LevelError, format, args, slog.String("event", "process.fatal"))
	os.Exit(1)
}

// logf is the shared implementation. Beyond the formatted message it emits:
//
//   - component: the "[tag]" or "tag:" prefix the codebase's log lines
//     conventionally start with, so lines can be filtered by subsystem;
//   - error: the text of the first error argument, so the cause is a field
//     of its own rather than only a substring of msg;
//   - source: file:line of the caller, which is what turns "claim: EOF"
//     into something findable.
func logf(ctx context.Context, lvl slog.Level, format string, args []any, extra ...slog.Attr) {
	logger := slog.Default()
	if !logger.Enabled(ctx, lvl) {
		return
	}
	msg := fmt.Sprintf(format, args...)
	var pcs [1]uintptr
	runtime.Callers(3, pcs[:]) // runtime.Callers, logf, exported wrapper
	r := slog.NewRecord(time.Now(), lvl, msg, pcs[0])
	if c := Component(msg); c != "" {
		r.AddAttrs(slog.String("component", c))
	}
	if err := firstError(args); err != nil {
		r.AddAttrs(slog.String("error", err.Error()))
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			r.AddAttrs(slog.Bool("error_cancelled", true))
		}
	}
	if fn := callerSource(pcs[0]); fn != "" {
		r.AddAttrs(slog.String("source", fn))
	}
	r.AddAttrs(extra...)
	_ = logger.Handler().Handle(ctx, r)
}

func firstError(args []any) error {
	for _, a := range args {
		if err, ok := a.(error); ok && err != nil {
			return err
		}
	}
	return nil
}

func callerSource(pc uintptr) string {
	if pc == 0 {
		return ""
	}
	frame, _ := runtime.CallersFrames([]uintptr{pc}).Next()
	if frame.File == "" {
		return ""
	}
	file := frame.File
	// Keep "package/file.go" — the module path prefix adds nothing.
	if i := strings.LastIndex(file, "/"); i >= 0 {
		if j := strings.LastIndex(file[:i], "/"); j >= 0 {
			file = file[j+1:]
		}
	}
	return fmt.Sprintf("%s:%d", file, frame.Line)
}

// Component extracts the subsystem tag a log line starts with: the first word
// of a leading "[tag …]" ("[pipeline-3] …" → "pipeline", "[job x] …" → "job")
// or a leading "tag:" ("tracing: …" → "tracing"). Trailing replica/worker
// numbers are dropped so the field stays low-cardinality.
func Component(msg string) string {
	msg = strings.TrimSpace(msg)
	var word string
	switch {
	case strings.HasPrefix(msg, "["):
		end := strings.IndexByte(msg, ']')
		if end <= 1 {
			return ""
		}
		fields := strings.Fields(msg[1:end])
		if len(fields) == 0 {
			return ""
		}
		word = fields[0]
	default:
		colon := strings.IndexByte(msg, ':')
		if colon <= 0 || colon > 40 || strings.ContainsAny(msg[:colon], " \t[") ||
			(colon+1 < len(msg) && msg[colon+1] != ' ') {
			return ""
		}
		word = msg[:colon]
	}
	word = strings.TrimRight(word, "0123456789")
	word = strings.TrimRight(word, "-_#")
	if word == "" || len(word) > 40 {
		return ""
	}
	return strings.ToLower(word)
}
