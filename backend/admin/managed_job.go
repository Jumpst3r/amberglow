package admin

import (
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
)

// heartbeatEvery is how often a live run stores its progress and picks up a
// cancel request made on another replica.
const heartbeatEvery = 2 * time.Second

// managedJob is a long admin maintenance job whose runs are recorded in
// admin_job_runs. The replica running it keeps its progress in memory (the
// job's own state struct) and copies it to the row every few seconds, so any
// replica can report the run, cancel it, or refuse to start a second one.
type managedJob struct {
	kind string
	// snapshot returns the run's progress as the status endpoint reports it.
	// It takes the job's own state lock, never mu.
	snapshot func() gin.H

	mu        sync.Mutex
	runID     string // the live run on this replica, "" when none
	trigger   string
	startedBy string
	startedAt time.Time
	options   any
	stop      chan struct{}
	cancel    atomic.Bool
}

// begin records a new run, or returns db.ErrAdminJobRunning when one is live
// anywhere. On success the caller must start the work and call end when done.
func (j *managedJob) begin(trigger, startedBy string, options any) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.runID != "" {
		return db.ErrAdminJobRunning
	}
	id, err := db.StartAdminJobRun(j.kind, trigger, startedBy, options)
	if err != nil {
		return err
	}
	j.runID, j.trigger, j.startedBy, j.startedAt, j.options = id, trigger, startedBy, time.Now(), options
	j.cancel.Store(false)
	j.stop = make(chan struct{})
	stop := j.stop
	logging.Go("admin."+j.kind+".heartbeat", func() {
		t := time.NewTicker(heartbeatEvery)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				cancel, err := db.HeartbeatAdminJobRun(id, j.snapshot())
				if err != nil {
					logging.Errorf("%s: heartbeat: %v", j.kind, err)
				} else if cancel {
					j.cancel.Store(true)
				}
			}
		}
	})
	return nil
}

// end closes the live run with its final progress.
func (j *managedJob) end() {
	j.mu.Lock()
	id := j.runID
	j.runID = ""
	if j.stop != nil {
		close(j.stop)
		j.stop = nil
	}
	j.mu.Unlock()
	if id == "" {
		return
	}
	status := "finished"
	if j.cancel.Load() {
		status = "cancelled"
	}
	if err := db.FinishAdminJobRun(id, status, j.snapshot()); err != nil {
		logging.Errorf("%s: finish run %s: %v", j.kind, id, err)
	}
}

// cancelled reports whether the live run was asked to stop. Work loops check
// it between items, so a stop takes effect within one item.
func (j *managedJob) cancelled() bool { return j.cancel.Load() }

func (j *managedJob) running() bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.runID != ""
}

// currentRun is the id of this replica's live run, "" when it has none.
func (j *managedJob) currentRun() string {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.runID
}

// status is the job's status payload: the live progress when this replica is
// running it, otherwise the newest run as recorded, with "running", "status",
// "trigger", "started_by", "started_at", "finished_at" and "cancel_requested"
// set from the run itself.
func (j *managedJob) status() (gin.H, error) {
	j.mu.Lock()
	if j.runID != "" {
		resp := j.snapshot()
		resp["running"] = true
		resp["status"] = "running"
		resp["trigger"] = j.trigger
		resp["started_by"] = j.startedBy
		resp["started_at"] = j.startedAt
		resp["cancel_requested"] = j.cancel.Load()
		resp["options"] = j.options
		j.mu.Unlock()
		return resp, nil
	}
	j.mu.Unlock()

	r, err := db.LatestAdminJobRun(j.kind)
	if err != nil {
		return nil, err
	}
	if r == nil {
		resp := j.snapshot()
		resp["running"] = false
		resp["status"] = ""
		return resp, nil
	}
	resp := gin.H{}
	if err := json.Unmarshal(r.Snapshot, &resp); err != nil || len(resp) == 0 {
		resp = j.snapshot()
	}
	resp["running"] = r.Status == "running"
	resp["status"] = r.Status
	resp["trigger"] = r.Trigger
	resp["started_by"] = r.StartedBy
	resp["started_at"] = r.StartedAt
	resp["cancel_requested"] = r.CancelRequested
	resp["options"] = r.Options
	if r.FinishedAt != nil {
		resp["finished_at"] = *r.FinishedAt
	} else {
		delete(resp, "finished_at")
	}
	return resp, nil
}

// requestCancel asks the live run to stop, on whichever replica it runs.
func (j *managedJob) requestCancel() (bool, error) {
	if j.running() {
		j.cancel.Store(true)
	}
	return db.RequestAdminJobCancel(j.kind)
}

// cancelHandler serves POST /<job>/cancel.
func (j *managedJob) cancelHandler(c *gin.Context) {
	ok, err := j.requestCancel()
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("%s: cancel: %v", j.kind, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to cancel"})
		return
	}
	if !ok {
		c.JSON(http.StatusConflict, gin.H{"error": "nothing is running"})
		return
	}
	c.JSON(http.StatusAccepted, gin.H{"status": "cancelling"})
}

// startError maps a failed start to a response.
func startError(c *gin.Context, kind string, err error) {
	if errors.Is(err, db.ErrAdminJobRunning) {
		c.JSON(http.StatusConflict, gin.H{"error": kind + " is already running"})
		return
	}
	logging.Ctx(c.Request.Context()).Errorf("%s: start: %v", kind, err)
	c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to start " + kind})
}
