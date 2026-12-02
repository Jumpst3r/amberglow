package admin

import (
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/blob"
	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/logsafe"
	"github.com/Jumpst3r/amberglow/backend/rag"
)

// RegisterRoutes adds admin endpoints to the given router group.
// The group should already have AdminRequired middleware applied.
func RegisterRoutes(r *gin.RouterGroup) {
	r.Use(auditMutations())
	r.GET("/jobs", jobsHandler)
	r.GET("/stats", statsHandler)
	r.GET("/users", usersHandler)
	r.GET("/metadata-stats", metadataStatsHandler)
	r.GET("/pending-users", pendingUsersHandler)
	r.GET("/pending-users/count", pendingUsersCountHandler)
	registerUserRoutes(r)
	registerMetricsRoutes(r)
	r.POST("/reembed-all", reembedAllHandler)
	r.POST("/refresh-metadata", refreshMetadataHandler)
	r.GET("/refresh-metadata", refreshMetadataStatusHandler)
	r.POST("/backfill-metadata", backfillMetadataHandler)
	r.GET("/backfill-metadata", backfillMetadataStatusHandler)
	r.POST("/backfill-metadata/cancel", metadataJob.cancelHandler)
	r.POST("/refresh-metadata/cancel", refreshMetadataJob.cancelHandler)
	r.PUT("/job-schedules/:kind", setScheduleHandler)
	r.GET("/ingest", ingestHandler)
	r.GET("/chunk-stats", chunkStatsHandler)
	r.POST("/failed-jobs/:id/retry", retryFailedJobHandler)
	r.POST("/failed-jobs/dismiss", dismissFailedJobsHandler)
	r.PUT("/documents/:id/license", setDocumentLicenseHandler)
}

func statsHandler(c *gin.Context) {
	stats, err := db.GetDashboardStats()
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("stats: error: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load stats"})
		return
	}
	c.JSON(http.StatusOK, stats)
}

func jobsHandler(c *gin.Context) {
	c.JSON(http.StatusOK, rag.GetJobs())
}

// reembedAllHandler drops and recreates the Qdrant collection, then enqueues
// a re-embed job for every document whose PDF is still retrievable from blob
// storage. Existing Postgres rows (summaries, citations, abstracts, DBLP
// metadata, sharing/collections) are preserved — only the chunks in Qdrant
// are rebuilt. Workers are the ingestion-worker container, so processing
// scales horizontally with replica count.
//
// Designed to recover from a Qdrant volume wipe. Safe to run multiple times,
// though each invocation discards in-flight Qdrant points for any concurrent
// upload — admins should avoid running it during heavy ingest.
func reembedAllHandler(c *gin.Context) {
	if !blob.Enabled() {
		c.JSON(http.StatusServiceUnavailable, gin.H{
			"error": "blob storage not configured; cannot stream PDFs to ingestion worker",
		})
		return
	}

	targets, err := db.ListReembedTargets()
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("reembed-all: ListReembedTargets: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list documents"})
		return
	}

	if err := rag.RecreateCollection(); err != nil {
		logging.Ctx(c.Request.Context()).Errorf("reembed-all: RecreateCollection: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to recreate Qdrant collection"})
		return
	}

	queued := 0
	skipped := 0
	var skippedDetails []string
	for _, t := range targets {
		collectionID := ""
		if t.CollectionID != nil {
			collectionID = *t.CollectionID
		}
		meta := rag.Metadata{
			DocID:           t.ID,
			FileName:        t.FileName,
			Description:     t.Description,
			Authors:         t.Authors,
			Version:         t.Version,
			UserName:        t.UserName,
			UserID:          t.UserID,
			PageCount:       t.PageCount,
			IsResearchPaper: t.IsResearchPaper,
			Collection:      t.Collection,
			CollectionID:    collectionID,
			ContentHash:     t.ContentHash,
			BlobName:        t.PDFBlobName,
			Reembed:         true,
		}
		if _, err := rag.SubmitJob("", meta); err != nil {
			logging.Ctx(c.Request.Context()).Errorf("reembed-all: SubmitJob doc %s: %v", t.ID, err)
			skipped++
			skippedDetails = append(skippedDetails, fmt.Sprintf("%s: submit failed: %v", t.ID, err))
			continue
		}
		queued++
	}

	logging.Ctx(c.Request.Context()).Infof("reembed-all: queued %d job(s), skipped %d", queued, skipped)
	c.JSON(http.StatusAccepted, gin.H{
		"total":   len(targets),
		"queued":  queued,
		"skipped": skipped,
		"errors":  skippedDetails,
	})
}

// citationSources are the citation-data providers enabled for one document
// owner, after their integration opt-outs.
type citationSources struct{ useOC, useOA bool }

// none reports whether the owner has opted out of every citation source, so
// there is nothing to fetch for their documents.
func (s citationSources) none() bool { return !s.useOC && !s.useOA }

// newSourceResolver returns a memoized lookup of a document owner's enabled
// citation sources, so a user's whole library costs a single prefs query rather
// than one per document. The returned function is not safe for concurrent use;
// the bulk jobs walk their documents sequentially.
func newSourceResolver(logPrefix string) func(userID string) citationSources {
	cache := make(map[string]citationSources)
	return func(userID string) citationSources {
		if s, ok := cache[userID]; ok {
			return s
		}
		disableOC, _, _, disableOA, err := db.GetIntegrationPrefs(userID)
		if err != nil {
			logging.Errorf("%s: GetIntegrationPrefs(%s): %v", logPrefix, logsafe.User(userID), err)
		}
		s := citationSources{useOC: !disableOC, useOA: !disableOA}
		cache[userID] = s
		return s
	}
}

func usersHandler(c *gin.Context) {
	users, err := db.ListDistinctUserIDs()
	if err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list users"})
		return
	}
	c.JSON(http.StatusOK, users)
}

func metadataStatsHandler(c *gin.Context) {
	stats, err := db.GetMetadataStats()
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("metadata-stats: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load metadata stats"})
		return
	}
	c.JSON(http.StatusOK, stats)
}

func pendingUsersHandler(c *gin.Context) {
	users, err := db.ListPendingUsers()
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("pending-users: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list pending users"})
		return
	}
	c.JSON(http.StatusOK, users)
}

// pendingUsersCountHandler backs the admin badge. Approval is a human action
// nothing pushes to whoever has to take it, so the count is polled from the
// app shell rather than only being visible to an admin already looking at the
// console. A failure here must not surface as an error banner over ordinary
// work — the client treats a non-200 as "nothing to report" and retries.
func pendingUsersCountHandler(c *gin.Context) {
	n, err := db.CountPendingUsers()
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("pending-users-count: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to count pending users"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"count": n})
}
