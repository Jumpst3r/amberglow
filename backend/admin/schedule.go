package admin

import (
	"errors"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/middleware"
)

// processStart delays the first scheduled run after a deploy, so a rollout
// that restarts every replica does not also start a library-wide pass.
var processStart = time.Now()

const scheduleWarmup = 10 * time.Minute

// scheduledJobs are the jobs a schedule can start, in the order they are
// considered: the backfill supplies DOIs the refresh then uses.
var scheduledJobs = []struct {
	job   *managedJob
	start func() error
}{
	{metadataJob, func() error { _, err := startMetadataBackfill("scheduled", ""); return err }},
	{refreshMetadataJob, func() error { _, err := startRefreshMetadata("scheduled", "", false); return err }},
}

// runDueSchedules starts at most one due job per tick, and none while another
// maintenance job is live: both lean on the same rate-limited upstream APIs.
func runDueSchedules() {
	if time.Since(processStart) < scheduleWarmup {
		return
	}
	for _, sj := range scheduledJobs {
		r, err := db.LatestAdminJobRun(sj.job.kind)
		if err != nil {
			logging.Errorf("schedule: latest %s run: %v", sj.job.kind, err)
			return
		}
		if r != nil && r.Status == "running" {
			return
		}
	}
	schedules, err := db.ListAdminJobSchedules()
	if err != nil {
		logging.Errorf("schedule: list: %v", err)
		return
	}
	due := map[string]bool{}
	for _, s := range schedules {
		due[s.Kind] = s.Enabled && s.NextRunAt != nil && !s.NextRunAt.After(time.Now())
	}
	for _, sj := range scheduledJobs {
		if !due[sj.job.kind] {
			continue
		}
		if err := sj.start(); err != nil && !errors.Is(err, db.ErrAdminJobRunning) {
			logging.Errorf("schedule: start %s: %v", sj.job.kind, err)
		} else if err == nil {
			logging.Infof("schedule: started %s", sj.job.kind)
		}
		return
	}
}

// scheduleFor is the schedule a job's status reports; nil when unreadable.
func scheduleFor(c *gin.Context, kind string) *db.AdminJobSchedule {
	s, err := db.GetAdminJobSchedule(kind)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("schedule %s: %v", kind, err)
		return nil
	}
	return s
}

func isScheduledKind(kind string) bool {
	for _, sj := range scheduledJobs {
		if sj.job.kind == kind {
			return true
		}
	}
	return false
}

// setScheduleHandler serves PUT /job-schedules/:kind {enabled, interval_days}.
func setScheduleHandler(c *gin.Context) {
	kind := c.Param("kind")
	if !isScheduledKind(kind) {
		c.JSON(http.StatusNotFound, gin.H{"error": "unknown job"})
		return
	}
	var body struct {
		Enabled      bool `json:"enabled"`
		IntervalDays int  `json:"interval_days"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || body.IntervalDays < 1 || body.IntervalDays > 90 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "interval_days must be between 1 and 90"})
		return
	}
	by := ""
	if u := middleware.GetUser(c); u != nil {
		by = u.Email
	}
	if err := db.SetAdminJobSchedule(kind, body.Enabled, body.IntervalDays, by); err != nil {
		logging.Ctx(c.Request.Context()).Errorf("schedule %s: set: %v", kind, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to save the schedule"})
		return
	}
	c.JSON(http.StatusOK, scheduleFor(c, kind))
}
