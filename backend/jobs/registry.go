package jobs

import (
	"fmt"
	"log/slog"
	"sort"
	"sync"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/logsafe"
)

// maxHistory is the maximum number of completed/failed jobs to retain in memory
// per type. Older jobs are still in the DB but pruned from the in-memory list.
const maxHistory = 500

// R is the global job registry, initialised by Init().
var R *Registry

// Init creates the global registry and loads recent jobs from the DB.
func Init() {
	R = &Registry{
		jobs: make(map[string]*Job),
	}
	if err := R.loadFromDB(); err != nil {
		logging.Errorf("[jobs] failed to load jobs from DB: %v", err)
	}
}

// Registry manages in-memory job references backed by the DB.
type Registry struct {
	mu   sync.Mutex
	jobs map[string]*Job // keyed by job ID
}

// Start creates a new job and registers it. Returns an error if a job of the
// same type is already running for the given user. The uniqueness is enforced
// by a partial unique index in Postgres (idx_jobs_one_running_per_user_type),
// so this is safe across processes with no TOCTOU race.
func (r *Registry) Start(jobType, userID string, extra map[string]any) (*Job, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	job, err := newJob(jobType, userID, extra)
	if err != nil {
		return nil, fmt.Errorf("job already running")
	}
	r.jobs[job.id] = job
	return job, nil
}

// StartMulti creates a new job without the one-per-user guard, for job types
// that allow several concurrent jobs per user (e.g. PDF processing).
func (r *Registry) StartMulti(jobType, userID string, extra map[string]any) *Job {
	r.mu.Lock()
	defer r.mu.Unlock()

	job, err := newJob(jobType, userID, extra)
	if err != nil {
		logging.Errorf("[jobs] failed to persist new multi-job: %v", err)
		return nil
	}
	r.jobs[job.id] = job
	return job
}

// Get returns the latest job snapshot for the given type and user, or nil.
func (r *Registry) Get(jobType, userID string) *Snapshot {
	r.mu.Lock()
	defer r.mu.Unlock()

	var latest *Job
	for _, j := range r.jobs {
		if j.jobType == jobType && j.userID == userID {
			if latest == nil || j.startedAt.After(latest.startedAt) {
				latest = j
			}
		}
	}
	if latest == nil {
		return nil
	}
	s := latest.Snapshot()
	return &s
}

// RecoverInterrupted fails the non-PDF jobs loaded from the DB at startup that
// are still marked running: they ran in this process's previous run and died
// with it.
//
// PDF jobs are left alone. The API creates them as "running" the moment they
// are queued, so at startup a running PDF job is far more often waiting in
// pdf_work_queue (or being processed by another worker) than interrupted. The
// work queue recovers the genuinely interrupted ones: ReclaimStalePDFWork
// returns a dead worker's claims, and RequeueOrphanedPDFJobs covers a job
// whose row never landed.
//
// Only jobs in this process's registry are failed: with several processes,
// a global DB sweep would kill jobs another one is legitimately running.
func (r *Registry) RecoverInterrupted() {
	r.mu.Lock()
	var failedJobs []*Job
	defer func() {
		r.mu.Unlock()
		// Emit outside the locks: a direct status write publishes nothing on
		// its own, and open streams no longer poll.
		for _, j := range failedJobs {
			j.emit()
		}
	}()

	failed := 0
	for _, j := range r.jobs {
		j.mu.Lock()
		if j.status == "running" && j.jobType != "pdf" {
			j.status = "failed"
			j.errMsg = "interrupted by server restart"
			j.extra["stage"] = "failed"
			failed++
			logging.Warnf("[jobs] WARN: recovered interrupted job %s (type=%s, user=%s)", j.id, j.jobType, logsafe.User(j.userID))
			if dbErr := db.UpdateJobStatus(j.id, "failed", j.errMsg); dbErr != nil {
				logging.Errorf("[jobs] persist fail %s: %v", j.id, dbErr)
			}
			failedJobs = append(failedJobs, j)
		}
		j.mu.Unlock()
	}

	if failed > 0 {
		logging.Warnf("[jobs] WARN: recovered %d in-memory non-PDF jobs", failed)
	}
}

// FailJob marks a job as failed with the given error. Exposed so the rag
// package can fail jobs it decides not to resume.
func (r *Registry) FailJob(j *Job, errMsg string) {
	j.mu.Lock()
	j.status = "failed"
	j.errMsg = errMsg
	j.extra["stage"] = "failed"
	j.mu.Unlock()

	if dbErr := db.UpdateJobStatus(j.id, "failed", errMsg); dbErr != nil {
		logging.Errorf("[jobs] persist fail %s: %v", j.id, dbErr)
	}
	if dbErr := db.UpdateJobExtra(j.id, j.extra); dbErr != nil {
		logging.Errorf("[jobs] persist extra %s: %v", j.id, dbErr)
	}
	j.logLifecycle(slog.LevelError, "job.failed", errAttr(errMsg))
	j.emit()
}

// GetByID returns the Job pointer for the given job ID, or nil if not found.
func (r *Registry) GetByID(id string) *Job {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.jobs[id]
}

// Restore adds a job from a DB row into the in-memory registry without
// creating a new DB entry. If the job is already registered the existing
// entry is returned unchanged. Workers use it for jobs submitted by another
// process, which are absent from the local registry.
func (r *Registry) Restore(row db.JobRow) *Job {
	r.mu.Lock()
	defer r.mu.Unlock()
	if existing, ok := r.jobs[row.ID]; ok {
		return existing
	}
	j := fromRow(row)
	r.jobs[j.id] = j
	return j
}

// Prune removes old completed/failed jobs from memory for the given type.
func (r *Registry) Prune(jobType string, maxKeep int) {
	r.mu.Lock()
	defer r.mu.Unlock()

	var finished []*Job
	for _, j := range r.jobs {
		if j.jobType != jobType {
			continue
		}
		j.mu.Lock()
		terminal := isTerminal(j.status)
		j.mu.Unlock()
		if terminal {
			finished = append(finished, j)
		}
	}

	if len(finished) <= maxKeep {
		return
	}

	sort.Slice(finished, func(i, k int) bool {
		return finished[i].startedAt.After(finished[k].startedAt)
	})

	for _, j := range finished[maxKeep:] {
		delete(r.jobs, j.id)
	}
}

// loadFromDB loads recent jobs from the database into memory.
func (r *Registry) loadFromDB() error {
	types := []string{"pdf", "citation-count"}
	for _, t := range types {
		rows, err := db.ListJobsByType(t, maxHistory)
		if err != nil {
			logging.Errorf("[jobs] load %s from DB: %v", t, err)
			continue
		}
		for _, row := range rows {
			if _, exists := r.jobs[row.ID]; !exists {
				r.jobs[row.ID] = fromRow(row)
			}
		}
	}
	return nil
}
