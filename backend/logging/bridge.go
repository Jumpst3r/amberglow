package logging

import (
	"context"
	"log/slog"
	"strings"
	"time"
)

// bridgeWriter receives output from the standard library log package — still
// used by third-party code and by anything not yet on the leveled helpers —
// and re-emits each line as a structured record.
//
// slog's built-in bridge files every such line under INFO, which both hides
// errors from level-based queries and, worse, drops them entirely when
// LOG_LEVEL is raised to warn. Here the level is inferred from the text.
type bridgeWriter struct{}

func (bridgeWriter) Write(p []byte) (int, error) {
	msg := strings.TrimRight(string(p), "\r\n")
	lvl := InferLevel(msg)
	ctx := context.Background()
	logger := slog.Default()
	if !logger.Enabled(ctx, lvl) {
		return len(p), nil
	}
	r := slog.NewRecord(time.Now(), lvl, msg, 0)
	r.AddAttrs(slog.String("logger", "stdlib"))
	if c := Component(msg); c != "" {
		r.AddAttrs(slog.String("component", c))
	}
	_ = logger.Handler().Handle(ctx, r)
	return len(p), nil
}

var (
	errorMarkers = []string{
		"error", "failed", "failure", "panic", "fatal", "cannot ", "can't ",
		"unable to", "refused", "unexpected eof", "broken pipe", "no such host",
		"connection reset",
	}
	warnMarkers = []string{
		"warn", "retrying", "retry ", "invalid", "timed out", "timeout",
		"deadline exceeded", "skipping", "dropped", "not enforced", "degraded",
		"rate limit", "throttl",
	}
)

// InferLevel guesses a level for an unleveled log line. It errs towards the
// more severe level: a misfiled warning costs a glance, a misfiled error
// costs an outage nobody sees.
func InferLevel(msg string) slog.Level {
	lower := strings.ToLower(msg)
	switch {
	case strings.HasPrefix(lower, "debug"):
		return slog.LevelDebug
	case containsAny(lower, errorMarkers):
		return slog.LevelError
	case containsAny(lower, warnMarkers):
		return slog.LevelWarn
	default:
		return slog.LevelInfo
	}
}

func containsAny(s string, needles []string) bool {
	for _, n := range needles {
		if strings.Contains(s, n) {
			return true
		}
	}
	return false
}
