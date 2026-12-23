package admin

import (
	"net/http"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/blob"
	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/middleware"
	"github.com/Jumpst3r/amberglow/backend/rag"
	"github.com/Jumpst3r/amberglow/backend/workerwake"
)

// The backfill reads the figures and tables of papers added before the app
// did so, or read by an older version of the reader. The ingestion worker
// does the work, from the queue new uploads use, at no AI cost; a run here
// fills the queue and follows it. Totals only, like the other jobs.

type backfillFiguresCounters struct {
	Total     int `json:"total"`
	Processed int `json:"processed"`
	Failed    int `json:"failed"`
	WithNone  int `json:"with_none"` // read, but no figure or table found
	Figures   int `json:"figures"`
	Tables    int `json:"tables"`
}

var backfillFiguresState struct {
	sync.Mutex
	counters backfillFiguresCounters
}

var backfillFiguresJob = &managedJob{kind: "backfill-figures", snapshot: func() gin.H {
	backfillFiguresState.Lock()
	defer backfillFiguresState.Unlock()
	return gin.H{"counters": backfillFiguresState.counters}
}}

const (
	backfillFiguresPoll = 2 * time.Second
	// backfillFiguresWake is how often a deployment whose worker scales to
	// zero is told that work still waits.
	backfillFiguresWake = 25 * time.Second
)

func backfillFiguresHandler(c *gin.Context) {
	if !blob.Enabled() {
		c.JSON(http.StatusConflict, gin.H{"error": "file storage is off, so there are no PDFs to read"})
		return
	}
	startedBy := ""
	if u := middleware.GetUser(c); u != nil {
		startedBy = u.Email
	}
	total, err := startBackfillFigures(startedBy, "")
	if err != nil {
		startError(c, backfillFiguresJob.kind, err)
		return
	}
	c.JSON(http.StatusAccepted, gin.H{"status": "started", "total": total})
}

// startBackfillFigures queues every paper that needs reading and follows the
// queue in the background. With resume, the id of an interrupted run, it
// carries that run on instead.
func startBackfillFigures(startedBy, resume string) (int, error) {
	options := gin.H{"version": rag.FiguresVersion}
	if resume != "" {
		options["resumed"] = true
	}
	if err := backfillFiguresJob.begin("manual", startedBy, options); err != nil {
		return 0, err
	}
	runID := backfillFiguresJob.currentRun()
	setBackfillFiguresProgress(db.FigureBackfillProgress{})

	var total int
	var err error
	if resume != "" {
		total, err = db.AdoptFigureBackfill(resume, runID)
	} else {
		total, err = db.EnqueueFigureBackfill(runID, rag.FiguresVersion)
	}
	if err != nil {
		backfillFiguresJob.end()
		return 0, err
	}
	if p, err := db.FigureBackfillProgressOf(runID); err == nil {
		setBackfillFiguresProgress(p)
	}
	logging.Infof("%s: starting: %d document(s) queued", backfillFiguresJob.kind, total)
	logging.Go("admin.followBackfillFigures", func() {
		defer backfillFiguresJob.end()
		followBackfillFigures(runID)
	})
	return total, nil
}

func setBackfillFiguresProgress(p db.FigureBackfillProgress) {
	backfillFiguresState.Lock()
	defer backfillFiguresState.Unlock()
	backfillFiguresState.counters = backfillFiguresCounters{
		Total:     p.Pending + p.Running + p.Done + p.Failed + p.Cancelled,
		Processed: p.Done + p.Failed,
		Failed:    p.Failed, WithNone: p.WithNone, Figures: p.Figures, Tables: p.Tables,
	}
}

// followBackfillFigures reports a run's progress until its queue is empty or
// the run is stopped.
func followBackfillFigures(runID string) {
	var woken time.Time
	for {
		if backfillFiguresJob.cancelled() {
			if err := db.CancelFigureBackfill(runID); err != nil {
				logging.Errorf("%s: cancel: %v", backfillFiguresJob.kind, err)
			}
		}
		p, err := db.FigureBackfillProgressOf(runID)
		if err != nil {
			logging.Errorf("%s: progress: %v", backfillFiguresJob.kind, err)
		} else {
			setBackfillFiguresProgress(p)
			if p.Pending == 0 && (p.Running == 0 || backfillFiguresJob.cancelled()) {
				logging.Infof("%s: done: %+v", backfillFiguresJob.kind, p)
				return
			}
			if p.Pending > 0 && time.Since(woken) > backfillFiguresWake {
				woken = time.Now()
				workerwake.Notify()
			}
		}
		time.Sleep(backfillFiguresPoll)
	}
}

// resumeBackfillFigures carries on a run whose API process ended (a deploy,
// a crash) with papers still queued.
func resumeBackfillFigures() {
	last, err := db.LatestAdminJobRun(backfillFiguresJob.kind)
	if err != nil {
		logging.Errorf("%s: resume: %v", backfillFiguresJob.kind, err)
		return
	}
	if last == nil || last.Status != "interrupted" {
		return
	}
	if last.CancelRequested {
		if err := db.CancelFigureBackfill(last.ID); err != nil {
			logging.Errorf("%s: resume: %v", backfillFiguresJob.kind, err)
		}
		return
	}
	p, err := db.FigureBackfillProgressOf(last.ID)
	if err != nil || p.Pending+p.Running == 0 {
		return
	}
	if _, err := startBackfillFigures(last.StartedBy, last.ID); err != nil && err != db.ErrAdminJobRunning {
		logging.Errorf("%s: resume: %v", backfillFiguresJob.kind, err)
	}
}

func backfillFiguresStatusHandler(c *gin.Context) {
	resp, err := backfillFiguresJob.status()
	if err == nil {
		// How many papers a run started now would read.
		var n int
		if n, err = db.CountFigureBackfillEligible(rag.FiguresVersion); err == nil {
			resp["remaining"] = n
		}
	}
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("%s: status: %v", backfillFiguresJob.kind, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load status"})
		return
	}
	c.JSON(http.StatusOK, resp)
}
