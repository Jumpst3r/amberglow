package user

import (
	"math"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/library"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/middleware"
	"github.com/Jumpst3r/amberglow/backend/workerwake"
)

// registerTrashRoutes wires the trash endpoints. They are in their own file
// because they are the one group that deliberately reaches rows every other
// handler filters out.
func registerTrashRoutes(r *gin.RouterGroup) {
	r.GET("/documents/trash", trashListHandler)
	r.POST("/documents/trash/empty", emptyTrashHandler)
	r.POST("/documents/:id/restore", restoreDocumentHandler)
	r.DELETE("/documents/:id/purge", purgeDocumentHandler)
}

// trashEntry is one row of the trash view: the paper, plus how long is left.
type trashEntry struct {
	db.TrashedDocument
	// DaysRemaining is what the UI shows per row. It is computed here rather
	// than in the browser so one server-side retention setting decides it, and
	// a clock skewed by a timezone cannot report a paper as already gone.
	DaysRemaining int       `json:"days_remaining"`
	PurgesAt      time.Time `json:"purges_at"`
}

func trashListHandler(c *gin.Context) {
	u := middleware.GetUser(c)

	docs, err := db.ListTrashedDocuments(u.Email)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("user trashList: ListTrashedDocuments error: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list trash"})
		return
	}

	retention := db.TrashRetention()
	now := time.Now()
	out := make([]trashEntry, 0, len(docs))
	for _, d := range docs {
		purgesAt := d.DeletedAt.Add(retention)
		out = append(out, trashEntry{TrashedDocument: d, DaysRemaining: trashDaysRemaining(purgesAt, now), PurgesAt: purgesAt})
	}

	c.JSON(http.StatusOK, gin.H{
		"documents":      out,
		"retention_days": int(retention.Hours() / 24),
		"now":            now,
	})
}

// ownedTrashedDocument loads a document the caller owns and that is actually in
// the trash. Restoring or purging something that is not trashed is a 404 rather
// than a silent no-op, so a stale tab cannot purge a live paper.
func ownedTrashedDocument(c *gin.Context) (*db.Document, bool) {
	u := middleware.GetUser(c)
	doc, err := db.GetDocument(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "document not found"})
		return nil, false
	}
	if doc.UserID != u.Email {
		c.JSON(http.StatusForbidden, gin.H{"error": "not your document"})
		return nil, false
	}
	if doc.DeletedAt == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "document is not in the trash"})
		return nil, false
	}
	return doc, true
}

func restoreDocumentHandler(c *gin.Context) {
	doc, ok := ownedTrashedDocument(c)
	if !ok {
		return
	}

	u := middleware.GetUser(c)
	if _, _, err := library.RestoreDocument(u.Email, doc); err != nil {
		logging.Ctx(c.Request.Context()).Errorf("user restoreDocument: RestoreDocument error: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to restore document"})
		return
	}
	// The chunks were never removed, only flagged; clearing the flag puts the
	// paper back in retrieval along with its highlights, notes and tags.
	markTrashedInQdrant(doc.ID, false)

	c.JSON(http.StatusOK, gin.H{"status": "restored", "id": doc.ID})
}

func purgeDocumentHandler(c *gin.Context) {
	doc, ok := ownedTrashedDocument(c)
	if !ok {
		return
	}

	if err := db.PurgeDocument(doc.ID); err != nil {
		logging.Ctx(c.Request.Context()).Errorf("user purgeDocument: PurgeDocument error: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to delete document"})
		return
	}
	// Now the chunks and the blob really do go.
	if err := db.EnqueueDocumentCleanup(doc.ID, doc.PDFBlobName); err != nil {
		logging.Ctx(c.Request.Context()).Errorf("user purgeDocument: enqueue cleanup error: %v", err)
	}
	workerwake.Notify()

	c.JSON(http.StatusOK, gin.H{"status": "purged", "id": doc.ID})
}

func emptyTrashHandler(c *gin.Context) {
	u := middleware.GetUser(c)

	docs, err := db.ListTrashForPurge(u.Email)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("user emptyTrash: ListTrashForPurge error: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list trash"})
		return
	}

	purged, failed := 0, 0
	for _, d := range docs {
		if err := db.PurgeDocument(d.ID); err != nil {
			logging.Ctx(c.Request.Context()).Errorf("user emptyTrash: PurgeDocument %s: %v", d.ID, err)
			failed++
			continue
		}
		if err := db.EnqueueDocumentCleanup(d.ID, d.PDFBlobName); err != nil {
			logging.Ctx(c.Request.Context()).Errorf("user emptyTrash: enqueue cleanup for %s: %v", d.ID, err)
		}
		purged++
	}
	if purged > 0 {
		workerwake.Notify()
	}

	if purged == 0 && failed > 0 {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to empty trash", "purged": 0})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ok", "purged": purged, "failed": failed})
}

// trashDaysRemaining counts the days left before a trashed paper is purged,
// rounded up: a paper deleted a minute ago has the full retention left, so it
// reads "30 days left" beside the shelf's "removed for good after 30 days".
// Zero once the time is up.
func trashDaysRemaining(purgesAt, now time.Time) int {
	left := purgesAt.Sub(now)
	if left <= 0 {
		return 0
	}
	return int(math.Ceil(left.Hours() / 24))
}
