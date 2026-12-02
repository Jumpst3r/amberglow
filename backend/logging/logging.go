// Package logging configures the process-wide logger used by the API and
// worker binaries. ACA collects stdout/stderr, so JSON is deliberately written
// to stdout and is the single canonical log format for the application.
//
// Three pieces make the records worth querying:
//
//   - a context-aware handler (handler.go) that stamps every record logged
//     with a context with the request, trace, job and user it belongs to, so
//     one failing request or job can be followed across log lines;
//   - leveled printf helpers (printf.go) — Errorf, Warnf, Infof, Debugf and
//     their Ctx(ctx) forms — that keep the familiar format strings while
//     emitting real levels, a component field and the error text as its own
//     attribute;
//   - a bridge (bridge.go) that still catches the standard library log
//     package, used by third-party code, and infers a level for it instead of
//     filing every line, errors included, under INFO.
package logging

import (
	"io"
	"log"
	"log/slog"
	"os"
	"strings"
)

// level is the process-wide minimum level, settable at startup from
// LOG_LEVEL and adjustable at runtime with SetLevel.
var level slog.LevelVar

// Init installs a JSON slog handler and bridges the standard library log
// package to it.
func Init(service string) {
	initWith(os.Stdout, service)
}

func initWith(w io.Writer, service string) {
	level.Set(parseLevel(os.Getenv("LOG_LEVEL")))

	base := slog.NewJSONHandler(w, &slog.HandlerOptions{Level: &level})
	logger := slog.New(&contextHandler{inner: base}).With(
		slog.String("service", service),
		slog.String("environment", environment()),
	)
	// SetDefault would itself redirect the standard log package into slog,
	// but always at INFO. Installing our own writer afterwards replaces that
	// with one that infers the level, so LOG_LEVEL=warn keeps error lines.
	slog.SetDefault(logger)
	log.SetFlags(0)
	log.SetPrefix("")
	log.SetOutput(bridgeWriter{})
}

// SetLevel changes the minimum level at runtime.
func SetLevel(l slog.Level) { level.Set(l) }

// Level reports the current minimum level.
func Level() slog.Level { return level.Level() }

func environment() string {
	for _, key := range []string{"APP_ENV", "ENVIRONMENT"} {
		if value := strings.TrimSpace(os.Getenv(key)); value != "" {
			return value
		}
	}
	return "unknown"
}

func parseLevel(value string) slog.Level {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "debug":
		return slog.LevelDebug
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}
