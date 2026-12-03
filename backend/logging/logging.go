// Package logging configures the process-wide logger used by the API and
// worker binaries. Records are written to stdout as JSON, the application's
// single log format, for the container runtime to collect.
//
//   - handler.go stamps every record logged with a context with the request,
//     trace, job and user it belongs to;
//   - printf.go provides leveled printf helpers (Errorf, Warnf, Infof and
//     their Ctx(ctx) forms) that add a component field and the error text as
//     its own attribute;
//   - bridge.go catches the standard library log package, still used by
//     third-party code, and infers a level instead of filing everything under
//     INFO.
package logging

import (
	"io"
	"log"
	"log/slog"
	"os"
	"strings"
)

// level is the process-wide minimum level, set at startup from LOG_LEVEL.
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
	// SetDefault redirects the standard log package into slog at INFO;
	// installing bridgeWriter afterwards replaces that with one that infers
	// the level, so LOG_LEVEL=warn keeps error lines.
	slog.SetDefault(logger)
	log.SetFlags(0)
	log.SetPrefix("")
	log.SetOutput(bridgeWriter{})
}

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
