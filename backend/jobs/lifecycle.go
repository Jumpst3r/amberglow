package jobs

import (
	"context"
	"log/slog"
	"time"

	"github.com/Jumpst3r/amberglow/backend/logging"
)

// Context returns parent decorated with this job's correlation fields, so
// every record logged with it carries job_id, job_type and user_ref.
func (j *Job) Context(parent context.Context) context.Context {
	if parent == nil {
		parent = context.Background()
	}
	return logging.WithUser(logging.WithJob(parent, j.id, j.jobType), j.userID)
}

// logLifecycle emits one structured job lifecycle record (job.started,
// job.stage, job.completed, job.failed). These are the records to query for
// failure rates by type or stage and for time spent per stage: unlike the
// free-text progress lines, every one carries the same fields.
func (j *Job) logLifecycle(level slog.Level, event string, attrs ...slog.Attr) {
	j.mu.Lock()
	stage, _ := j.extra["stage"].(string)
	status := j.status
	started := j.startedAt
	j.mu.Unlock()

	base := []slog.Attr{
		slog.String("event", event),
		slog.String("component", "jobs"),
		slog.String("status", status),
	}
	if stage != "" {
		base = append(base, slog.String("stage", stage))
	}
	if !started.IsZero() {
		base = append(base, slog.Int64("elapsed_ms", time.Since(started).Milliseconds()))
	}
	slog.LogAttrs(j.Context(context.Background()), level, event, append(base, attrs...)...)
}

func errAttr(msg string) slog.Attr { return slog.String("error", msg) }
