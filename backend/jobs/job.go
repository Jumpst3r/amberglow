package jobs

import (
	"log/slog"
	"sync"
	"time"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/jobevents"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/google/uuid"
)

// emit publishes a state-change notification for this job. Called after any
// status/stage transition is persisted so cross-replica SSE subscribers can
// react in real time (instead of waiting on the frontend's idle poll).
func (j *Job) emit() { j.publish(false) }

// publish sends the job's current state; progress marks an update that moved
// no status or stage (see jobevents.Event.Progress).
func (j *Job) publish(progress bool) {
	j.mu.Lock()
	stage, _ := j.extra["stage"].(string)
	e := jobevents.Event{
		UserID:   j.userID,
		JobID:    j.id,
		Type:     j.jobType,
		Status:   j.status,
		Stage:    stage,
		Progress: progress,
	}
	j.mu.Unlock()

	j.emitMu.Lock()
	j.lastEmit = time.Now()
	j.emitMu.Unlock()
	jobevents.Publish(e)
}

// progressEmitInterval bounds how often progress-only updates (counts,
// messages, batch tallies) reach subscribers. Transitions always emit at once.
const progressEmitInterval = time.Second

// emitThrottled publishes a progress update at most once per
// progressEmitInterval. An update that lands inside the window schedules one
// trailing emit at its end, so the last state always reaches subscribers.
func (j *Job) emitThrottled() {
	j.emitMu.Lock()
	if j.trailingEmit {
		j.emitMu.Unlock()
		return
	}
	wait := progressEmitInterval - time.Since(j.lastEmit)
	if wait <= 0 {
		j.emitMu.Unlock()
		j.publish(true)
		return
	}
	j.trailingEmit = true
	j.emitMu.Unlock()
	time.AfterFunc(wait, func() {
		j.emitMu.Lock()
		j.trailingEmit = false
		j.emitMu.Unlock()
		j.publish(true)
	})
}

// Job is the shared abstraction for all background job types. It provides
// thread-safe state management and automatic DB persistence.
type Job struct {
	mu sync.Mutex

	id        string
	userID    string
	jobType   string
	status    string
	current   int
	total     int
	message   string
	errMsg    string
	extra     map[string]any
	startedAt time.Time

	// lastProgressPersist is when SetProgressThrottled last wrote a count.
	lastProgressPersist time.Time

	// emitMu guards the progress-event throttle; separate from mu because
	// emit takes mu itself.
	emitMu       sync.Mutex
	lastEmit     time.Time
	trailingEmit bool
}

// Snapshot is a thread-safe, read-only copy of a Job's state.
type Snapshot struct {
	ID        string         `json:"id"`
	UserID    string         `json:"user_id"`
	Type      string         `json:"type"`
	Status    string         `json:"status"`
	Current   int            `json:"current"`
	Total     int            `json:"total"`
	Message   string         `json:"message,omitempty"`
	Error     string         `json:"error,omitempty"`
	Extra     map[string]any `json:"extra,omitempty"`
	StartedAt time.Time      `json:"started_at"`
}

// Progress returns the percentage (0–100) based on Current/Total.
func (s Snapshot) Progress() int {
	if s.Total <= 0 {
		return 0
	}
	return s.Current * 100 / s.Total
}

// newJob creates a new Job with a generated UUID, persists it to the DB,
// and returns the Job pointer. Returns an error if the DB insert fails
// (e.g. due to the unique constraint on running jobs per user+type).
func newJob(jobType, userID string, extra map[string]any) (*Job, error) {
	now := time.Now()
	if extra == nil {
		extra = map[string]any{}
	}

	j := &Job{
		id:        uuid.New().String(),
		userID:    userID,
		jobType:   jobType,
		status:    "running",
		extra:     extra,
		startedAt: now,
	}

	if _, err := db.InsertJob(db.JobRow{
		ID:        j.id,
		UserID:    userID,
		Type:      jobType,
		Status:    "running",
		Extra:     extra,
		StartedAt: now,
		UpdatedAt: now,
	}); err != nil {
		return nil, err
	}

	j.logLifecycle(slog.LevelInfo, "job.started")
	j.emit()
	return j, nil
}

// fromRow restores a Job from a DB row (used for loading history).
func fromRow(r db.JobRow) *Job {
	return &Job{
		id:        r.ID,
		userID:    r.UserID,
		jobType:   r.Type,
		status:    r.Status,
		current:   r.ProgressCurrent,
		total:     r.ProgressTotal,
		message:   r.Message,
		errMsg:    r.ErrorMessage,
		extra:     r.Extra,
		startedAt: r.StartedAt,
	}
}

func (j *Job) ID() string           { return j.id }
func (j *Job) UserID() string       { return j.userID }
func (j *Job) Type() string         { return j.jobType }
func (j *Job) StartedAt() time.Time { return j.startedAt }

// Extra returns a copy of the extra metadata map.
func (j *Job) Extra() map[string]any {
	j.mu.Lock()
	defer j.mu.Unlock()
	return copyMap(j.extra)
}

// SetProgress updates Current, Total, and Message atomically, then persists.
func (j *Job) SetProgress(current, total int, msg string) {
	j.mu.Lock()
	j.current = current
	j.total = total
	j.message = msg
	j.mu.Unlock()

	if err := db.UpdateJobProgress(j.id, current, total, msg); err != nil {
		logging.Errorf("[jobs] persist progress %s: %v", j.id, err)
	}
	j.emitThrottled()
}

// SetProgressThrottled is SetProgress for counts that move many times a
// second (pages parsed, chunks embedded): it keeps every value in memory but
// writes one to the database at most once per progressEmitInterval. A
// changed message (a new stage's count) and the final count, current ==
// total, are always written.
func (j *Job) SetProgressThrottled(current, total int, msg string) {
	j.mu.Lock()
	j.current = current
	j.total = total
	changedMsg := j.message != msg
	j.message = msg
	due := changedMsg || current >= total || time.Since(j.lastProgressPersist) >= progressEmitInterval
	if due {
		j.lastProgressPersist = time.Now()
	}
	j.mu.Unlock()
	if !due {
		return
	}
	if err := db.UpdateJobProgress(j.id, current, total, msg); err != nil {
		logging.Errorf("[jobs] persist progress %s: %v", j.id, err)
	}
	j.emitThrottled()
}

// SetExtra sets a key-value pair in the type-specific extra data.
func (j *Job) SetExtra(key string, val any) {
	j.mu.Lock()
	prevStage, _ := j.extra["stage"].(string)
	j.extra[key] = val
	extraCopy := copyMap(j.extra)
	j.mu.Unlock()

	if err := db.UpdateJobExtra(j.id, extraCopy); err != nil {
		logging.Errorf("[jobs] persist extra %s: %v", j.id, err)
	}
	// Stage drives the placeholder-card lifecycle on the frontend, so any
	// stage change should reach subscribers immediately. Other extra keys
	// (chunks_count, etc.) aren't user-visible state transitions.
	if key == "stage" {
		if s, _ := val.(string); s != prevStage && s != "failed" && s != "done" {
			// Terminal stages are covered by job.failed / job.completed.
			j.logLifecycle(slog.LevelInfo, "job.stage", slog.String("previous_stage", prevStage))
		}
		j.emit()
	}
}

// SetExtraLocal sets a key-value pair without persisting (for high-frequency updates).
func (j *Job) SetExtraLocal(key string, val any) {
	j.mu.Lock()
	j.extra[key] = val
	j.mu.Unlock()
}

// PersistExtra writes the current extra map to DB.
func (j *Job) PersistExtra() {
	j.mu.Lock()
	extraCopy := copyMap(j.extra)
	j.mu.Unlock()
	if err := db.UpdateJobExtra(j.id, extraCopy); err != nil {
		logging.Errorf("[jobs] persist extra %s: %v", j.id, err)
	}
	// Batch workers stage several local changes (tallies, a preview, the
	// awaiting_confirm stage) and persist them here in one go.
	j.emitThrottled()
}

// Fail marks the job as failed/errored.
func (j *Job) Fail(err error) { j.FailWithStatus("failed", err) }

// FailWithStatus marks the job with a custom failure status (e.g., "error").
// The job carries the failure's public message (see PublicMessage), which is
// all its owner is ever sent; the full error goes to the logs and to the
// row's error_detail, which only the admin console reads.
func (j *Job) FailWithStatus(status string, err error) {
	public, detail := "", ""
	if err != nil {
		public, detail = PublicMessage(err), err.Error()
	}
	j.mu.Lock()
	j.status = status
	if err != nil {
		j.errMsg = public
	}
	j.mu.Unlock()

	if dbErr := db.UpdateJobFailure(j.id, status, public, detail); dbErr != nil {
		logging.Errorf("[jobs] persist status %s: %v", j.id, dbErr)
	}
	j.logLifecycle(slog.LevelError, "job.failed", errAttr(detail))
	j.emit()
}

// Complete marks the job with the given completion status.
func (j *Job) Complete(status string) {
	j.mu.Lock()
	j.status = status
	if j.total > 0 {
		j.current = j.total
	}
	j.mu.Unlock()

	if err := db.UpdateJobStatus(j.id, status, ""); err != nil {
		logging.Errorf("[jobs] persist complete %s: %v", j.id, err)
	}
	j.logLifecycle(slog.LevelInfo, "job.completed")
	j.emit()
}

// SetStatus updates the job status.
func (j *Job) SetStatus(status string) {
	j.mu.Lock()
	j.status = status
	j.mu.Unlock()

	if err := db.UpdateJobStatus(j.id, status, ""); err != nil {
		logging.Errorf("[jobs] persist status %s: %v", j.id, err)
	}
	j.emit()
}

// RequestPause signals the job to pause at its next check point via DB flag.
func (j *Job) RequestPause() {
	if err := db.RequestJobPause(j.id); err != nil {
		logging.Errorf("[jobs] request pause %s: %v", j.id, err)
	}
}

// IsPauseRequested checks if a pause was requested (reads from DB for
// cross-replica visibility).
func (j *Job) IsPauseRequested() bool {
	requested, err := db.IsJobPauseRequested(j.id)
	if err != nil {
		logging.Errorf("[jobs] check pause %s: %v", j.id, err)
		return false
	}
	return requested
}

// Pause marks the job as paused with the given reason.
func (j *Job) Pause(reason string) {
	j.mu.Lock()
	j.status = "paused"
	j.extra["pause_reason"] = reason
	extraCopy := copyMap(j.extra)
	j.mu.Unlock()

	if err := db.UpdateJobStatus(j.id, "paused", ""); err != nil {
		logging.Errorf("[jobs] persist pause %s: %v", j.id, err)
	}
	if err := db.UpdateJobExtra(j.id, extraCopy); err != nil {
		logging.Errorf("[jobs] persist pause extra %s: %v", j.id, err)
	}
	if err := db.ClearJobPause(j.id); err != nil {
		logging.Errorf("[jobs] clear pause flag %s: %v", j.id, err)
	}
	j.emit()
}

// Status returns the current status.
func (j *Job) Status() string {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.status
}

// Current returns the current progress numerator.
func (j *Job) Current() int {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.current
}

// Snapshot returns a thread-safe copy of the job's state.
func (j *Job) Snapshot() Snapshot {
	j.mu.Lock()
	defer j.mu.Unlock()
	return Snapshot{
		ID:        j.id,
		UserID:    j.userID,
		Type:      j.jobType,
		Status:    j.status,
		Current:   j.current,
		Total:     j.total,
		Message:   j.message,
		Error:     j.errMsg,
		Extra:     copyMap(j.extra),
		StartedAt: j.startedAt,
	}
}

// IsTerminal returns true if the job is in a terminal state.
func (j *Job) IsTerminal() bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	return isTerminal(j.status)
}

// IsTerminalStatus reports whether a job status (as stored in the jobs table)
// is final: the job will not run again.
func IsTerminalStatus(status string) bool { return isTerminal(status) }

func isTerminal(status string) bool {
	switch status {
	case "done", "completed", "failed", "error":
		return true
	}
	return false
}

func copyMap(m map[string]any) map[string]any {
	if m == nil {
		return map[string]any{}
	}
	c := make(map[string]any, len(m))
	for k, v := range m {
		c[k] = v
	}
	return c
}
