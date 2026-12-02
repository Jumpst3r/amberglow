package admin

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/middleware"
	"github.com/Jumpst3r/amberglow/backend/reqlog"
	"github.com/Jumpst3r/amberglow/backend/user"
)

// A run reports totals only. It used to keep a per-paper list (title, DOI,
// counts before and after) for the console; which papers people hold is not
// the console's to list, so only the counters below leave the job.

type refreshMetadataCounters struct {
	Total         int `json:"total"`
	Processed     int `json:"processed"`
	Refreshed     int `json:"refreshed"`      // papers something was written for
	Throttled     int `json:"throttled"`      // refreshed within the last 24h, left alone
	Skipped       int `json:"skipped"`        // owner switched every citation source off
	NoData        int `json:"no_data"`        // no source answered; retried next run
	Changed       int `json:"changed"`        // papers that gained citations, references or citers
	NewCitations  int `json:"new_citations"`  // summed rise in cited-by counts
	NewCitingRows int `json:"new_citing"`     // summed new citing papers
	NewReferences int `json:"new_references"` // summed new references
}

// refreshMetadataState tracks the in-flight run, like the other bulk jobs.
var refreshMetadataState struct {
	sync.Mutex
	running    bool
	force      bool
	startedAt  time.Time
	finishedAt time.Time
	counters   refreshMetadataCounters
}

// refreshMetadataJob records the refresh's runs so every replica sees them.
var refreshMetadataJob = &managedJob{kind: "refresh-metadata", snapshot: refreshMetadataSnapshot}

func refreshMetadataSnapshot() gin.H {
	refreshMetadataState.Lock()
	defer refreshMetadataState.Unlock()
	return gin.H{
		"force":    refreshMetadataState.force,
		"counters": refreshMetadataState.counters,
	}
}

// refreshMetadataHandler starts a background pass that does, for every paper
// with a DOI, what "Refresh metadata" in a paper's detail pane does: re-pull
// references, the cited-by count and the citing papers from OpenCitations and
// OpenAlex. It goes through the same code as the manual refresh, so the shared
// upstream rate limiters, each owner's source opt-outs and the rule that a
// failed fetch never wipes stored data all apply. Papers refreshed in the last
// 24h are skipped, as they are for the manual refresh, unless ?force=true.
func refreshMetadataHandler(c *gin.Context) {
	startedBy := ""
	if u := middleware.GetUser(c); u != nil {
		startedBy = u.Email
	}
	resp, err := startRefreshMetadata("manual", startedBy, c.Query("force") == "true")
	if err != nil {
		startError(c, "refresh-metadata", err)
		return
	}
	c.JSON(http.StatusAccepted, resp)
}

// startRefreshMetadata starts a run, manual or scheduled.
func startRefreshMetadata(trigger, startedBy string, force bool) (gin.H, error) {
	docs, err := db.ListAllLibraryDocumentsWithDOI()
	if err != nil {
		return nil, fmt.Errorf("list documents: %w", err)
	}
	if err := refreshMetadataJob.begin(trigger, startedBy, gin.H{"force": force}); err != nil {
		return nil, err
	}
	refreshMetadataState.Lock()
	refreshMetadataState.running = true
	refreshMetadataState.force = force
	refreshMetadataState.startedAt = time.Now()
	refreshMetadataState.finishedAt = time.Time{}
	refreshMetadataState.counters = refreshMetadataCounters{Total: len(docs)}
	refreshMetadataState.Unlock()

	logging.Go("admin.runRefreshMetadata", func() {
		defer refreshMetadataJob.end()
		runRefreshMetadata(docs, force)
	})
	return gin.H{"status": "started", "total": len(docs), "force": force}, nil
}

func refreshMetadataStatusHandler(c *gin.Context) {
	resp, err := refreshMetadataJob.status()
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("refresh-metadata: status: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load status"})
		return
	}
	resp["schedule"] = scheduleFor(c, refreshMetadataJob.kind)
	c.JSON(http.StatusOK, resp)
}

func runRefreshMetadata(docs []db.Document, force bool) {
	defer func() {
		refreshMetadataState.Lock()
		refreshMetadataState.running = false
		refreshMetadataState.finishedAt = time.Now()
		logging.Infof("refresh-metadata: done — %+v", refreshMetadataState.counters)
		refreshMetadataState.Unlock()
	}()

	logging.Infof("refresh-metadata: starting — total=%d force=%v", len(docs), force)
	resolveSources := newSourceResolver("refresh-metadata")

	for _, d := range docs {
		if refreshMetadataJob.cancelled() {
			break
		}
		refreshOneMetadata(d, force, resolveSources)
	}
}

func refreshOneMetadata(d db.Document, force bool, resolveSources func(string) citationSources) {
	bump := func(f func(*refreshMetadataCounters)) {
		refreshMetadataState.Lock()
		refreshMetadataState.counters.Processed++
		f(&refreshMetadataState.counters)
		refreshMetadataState.Unlock()
	}

	src := resolveSources(d.UserID)
	if d.DOI == "" || src.none() {
		bump(func(c *refreshMetadataCounters) { c.Skipped++ })
		return
	}
	if !force && user.CitationsFresh(d.CitationsRefreshedAt) {
		bump(func(c *refreshMetadataCounters) { c.Throttled++ })
		return
	}

	refsBefore, errRefs := db.CountCitationsByDocID(d.ID)
	citingBefore, errCiting := db.CountCitingPapersByDocID(d.ID)

	ctx := reqlog.WithTag(context.Background(),
		fmt.Sprintf("refresh-metadata doc=%s doi=%s", d.ID, d.DOI))
	refreshed := user.RefreshDocumentCitations(ctx, d.ID, d.UserID, d.DOI, src.useOC, src.useOA, nil)
	if !refreshed {
		bump(func(c *refreshMetadataCounters) { c.NoData++ })
		return
	}

	var newCitations, newCiting, newRefs int
	if after, err := db.GetDocument(d.ID); err == nil && after.CitationCount != nil {
		prev := 0
		if d.CitationCount != nil {
			prev = *d.CitationCount
		}
		if diff := *after.CitationCount - prev; diff > 0 {
			newCitations = diff
		}
	}
	if errRefs == nil {
		if n, err := db.CountCitationsByDocID(d.ID); err == nil && n > refsBefore {
			newRefs = n - refsBefore
		}
	}
	if errCiting == nil {
		if n, err := db.CountCitingPapersByDocID(d.ID); err == nil && n > citingBefore {
			newCiting = n - citingBefore
		}
	}

	bump(func(c *refreshMetadataCounters) {
		c.Refreshed++
		if newCitations > 0 || newCiting > 0 || newRefs > 0 {
			c.Changed++
			c.NewCitations += newCitations
			c.NewCitingRows += newCiting
			c.NewReferences += newRefs
		}
	})
}
