package admin

import (
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/rag"
	"github.com/Jumpst3r/amberglow/backend/user"
)

// ingestHandler serves GET /ingest?days=: the PDF queue, why jobs fail, and
// the failed jobs not yet dismissed.
func ingestHandler(c *gin.Context) {
	days, _ := strconv.Atoi(c.DefaultQuery("days", "30"))
	h, err := db.GetIngestHealth(days, 200)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("ingest: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load ingest health"})
		return
	}
	c.JSON(http.StatusOK, h)
}

// retryFailedJobHandler re-runs a failed upload as its owner. A retry that is
// accepted dismisses the failure it replaces.
func retryFailedJobHandler(c *gin.Context) {
	id := c.Param("id")
	user.AdminRetryJob(c, id)
	if c.Writer.Status() == http.StatusAccepted {
		if _, err := db.DismissFailedJobs([]string{id}); err != nil {
			logging.Ctx(c.Request.Context()).Errorf("retry job %s: dismiss: %v", id, err)
		}
	}
}

// dismissFailedJobsHandler serves POST /failed-jobs/dismiss {ids}.
func dismissFailedJobsHandler(c *gin.Context) {
	var body struct {
		IDs []string `json:"ids"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || len(body.IDs) == 0 || len(body.IDs) > 500 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "ids must list 1 to 500 jobs"})
		return
	}
	n, err := db.DismissFailedJobs(body.IDs)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("dismiss failed jobs: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to dismiss"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"dismissed": n})
}

// chunkStatsHandler serves GET /chunk-stats: chunks, pages and file sizes per
// document and per account, against the per-document embedding limit, and
// the documents stored without being embedded. Counters and ids only; see
// db.GetChunkStats.
func chunkStatsHandler(c *gin.Context) {
	s, err := db.GetChunkStats(rag.MaxChunksPerDocument, 100, 50)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("chunk stats: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load chunk statistics"})
		return
	}
	c.JSON(http.StatusOK, s)
}
