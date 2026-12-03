package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// AdminJobStaleAfter is how long a running admin job may go without a
// heartbeat before it is taken to have died with its replica.
const AdminJobStaleAfter = 3 * time.Minute

// ErrAdminJobRunning is returned when a run of the kind is already live.
var ErrAdminJobRunning = errors.New("a run of this job is already in progress")

// AdminJobRun is one run of an admin maintenance job.
type AdminJobRun struct {
	ID              string          `json:"id"`
	Kind            string          `json:"kind"`
	Status          string          `json:"status"`
	Trigger         string          `json:"trigger"`
	StartedBy       string          `json:"started_by"`
	Options         json.RawMessage `json:"options"`
	Snapshot        json.RawMessage `json:"snapshot"`
	CancelRequested bool            `json:"cancel_requested"`
	StartedAt       time.Time       `json:"started_at"`
	HeartbeatAt     time.Time       `json:"heartbeat_at"`
	FinishedAt      *time.Time      `json:"finished_at,omitempty"`
}

const adminJobRunColumns = `id::text, kind, status, trigger, started_by, options, snapshot,
	cancel_requested, started_at, heartbeat_at, finished_at`

func scanAdminJobRun(row interface{ Scan(...any) error }) (*AdminJobRun, error) {
	var r AdminJobRun
	var opts, snap []byte
	if err := row.Scan(&r.ID, &r.Kind, &r.Status, &r.Trigger, &r.StartedBy, &opts, &snap,
		&r.CancelRequested, &r.StartedAt, &r.HeartbeatAt, &r.FinishedAt); err != nil {
		return nil, err
	}
	r.Options, r.Snapshot = opts, snap
	return &r, nil
}

// interruptStaleAdminJobs closes runs whose replica stopped sending
// heartbeats, so they no longer block a new run of their kind.
func interruptStaleAdminJobs(kind string) error {
	_, err := DB.Exec(`UPDATE admin_job_runs SET status = 'interrupted', finished_at = heartbeat_at
		WHERE kind = $1 AND status = 'running' AND heartbeat_at < NOW() - make_interval(secs => $2)`,
		kind, AdminJobStaleAfter.Seconds())
	return err
}

// StartAdminJobRun records a new live run, or returns ErrAdminJobRunning when
// another replica (or this one) already has one.
func StartAdminJobRun(kind, trigger, startedBy string, options any) (string, error) {
	if err := interruptStaleAdminJobs(kind); err != nil {
		return "", err
	}
	opts, err := json.Marshal(options)
	if err != nil {
		return "", err
	}
	var id string
	err = DB.QueryRow(`INSERT INTO admin_job_runs (kind, trigger, started_by, options)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (kind) WHERE status = 'running' DO NOTHING
		RETURNING id::text`, kind, trigger, startedBy, opts).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrAdminJobRunning
	}
	return id, err
}

// HeartbeatAdminJobRun stores a run's progress and reports whether someone has
// asked it to stop.
func HeartbeatAdminJobRun(id string, snapshot any) (cancel bool, err error) {
	snap, err := json.Marshal(snapshot)
	if err != nil {
		return false, err
	}
	err = DB.QueryRow(`UPDATE admin_job_runs SET snapshot = $2, heartbeat_at = NOW()
		WHERE id = $1 RETURNING cancel_requested`, id, snap).Scan(&cancel)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return cancel, err
}

// FinishAdminJobRun closes a run with its final progress.
func FinishAdminJobRun(id, status string, snapshot any) error {
	snap, err := json.Marshal(snapshot)
	if err != nil {
		return err
	}
	_, err = DB.Exec(`UPDATE admin_job_runs SET status = $2, snapshot = $3, finished_at = NOW(), heartbeat_at = NOW()
		WHERE id = $1`, id, status, snap)
	return err
}

// RequestAdminJobCancel asks the live run of kind to stop at its next check.
// It reports whether there was a live run to ask.
func RequestAdminJobCancel(kind string) (bool, error) {
	res, err := DB.Exec(`UPDATE admin_job_runs SET cancel_requested = TRUE
		WHERE kind = $1 AND status = 'running'`, kind)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// LatestAdminJobRun returns the newest run of kind, nil when it never ran. A
// running row whose heartbeat has gone stale is reported as interrupted.
func LatestAdminJobRun(kind string) (*AdminJobRun, error) {
	r, err := scanAdminJobRun(DB.QueryRow(`SELECT `+adminJobRunColumns+`
		FROM admin_job_runs WHERE kind = $1 ORDER BY started_at DESC LIMIT 1`, kind))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if r.Status == "running" && time.Since(r.HeartbeatAt) > AdminJobStaleAfter {
		r.Status = "interrupted"
		hb := r.HeartbeatAt
		r.FinishedAt = &hb
	}
	return r, nil
}

// AdminJobSchedule is when a job runs on its own.
type AdminJobSchedule struct {
	Kind         string     `json:"kind"`
	Enabled      bool       `json:"enabled"`
	IntervalDays int        `json:"interval_days"`
	UpdatedBy    string     `json:"updated_by"`
	UpdatedAt    time.Time  `json:"updated_at"`
	LastRunAt    *time.Time `json:"last_run_at,omitempty"`
	NextRunAt    *time.Time `json:"next_run_at,omitempty"`
}

// ListAdminJobSchedules returns every schedule, with when its job last started
// and, for an enabled one, when it is next due.
func ListAdminJobSchedules() ([]AdminJobSchedule, error) {
	rows, err := DB.Query(`SELECT s.kind, s.enabled, s.interval_days, s.updated_by, s.updated_at,
			(SELECT MAX(r.started_at) FROM admin_job_runs r WHERE r.kind = s.kind)
		FROM admin_job_schedules s ORDER BY s.kind`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AdminJobSchedule{}
	for rows.Next() {
		var s AdminJobSchedule
		if err := rows.Scan(&s.Kind, &s.Enabled, &s.IntervalDays, &s.UpdatedBy, &s.UpdatedAt, &s.LastRunAt); err != nil {
			return nil, err
		}
		if s.Enabled {
			next := time.Now()
			if s.LastRunAt != nil {
				if due := s.LastRunAt.Add(time.Duration(s.IntervalDays) * 24 * time.Hour); due.After(next) {
					next = due
				}
			}
			s.NextRunAt = &next
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// GetAdminJobSchedule returns one schedule, nil when kind has none.
func GetAdminJobSchedule(kind string) (*AdminJobSchedule, error) {
	all, err := ListAdminJobSchedules()
	if err != nil {
		return nil, err
	}
	for i := range all {
		if all[i].Kind == kind {
			return &all[i], nil
		}
	}
	return nil, nil
}

// SetAdminJobSchedule turns a job's schedule on or off and sets its interval.
func SetAdminJobSchedule(kind string, enabled bool, intervalDays int, updatedBy string) error {
	_, err := DB.Exec(`INSERT INTO admin_job_schedules (kind, enabled, interval_days, updated_by, updated_at)
		VALUES ($1, $2, $3, $4, NOW())
		ON CONFLICT (kind) DO UPDATE SET enabled = $2, interval_days = $3, updated_by = $4, updated_at = NOW()`,
		kind, enabled, intervalDays, updatedBy)
	return err
}
