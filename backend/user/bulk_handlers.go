package user

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/bibgen"
	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/middleware"
)

// maxBulkDocs bounds one selection-bar request. The library's "select all
// matching" can reach every paper, and a few thousand ids is still one
// reasonable query; beyond that the request is more likely a mistake.
const maxBulkDocs = 5000

// RegisterBulkRoutes wires the actions the library's selection bar applies to
// many papers at once.
func RegisterBulkRoutes(r *gin.RouterGroup) {
	r.POST("/documents/bib", selectionBibHandler)
	r.POST("/documents/tags/bulk", bulkTagsHandler)
	r.PUT("/documents/read-later/bulk", bulkReadLaterHandler)
	r.GET("/tags/:tagId/bib", tagBibHandler)
}

// tagBibHandler exports the papers carrying one of the caller's tags, in the
// same formats as a collection export. A tag cuts across collections, so this
// is the bibliography of a thesis chapter or a reading-group week.
func tagBibHandler(c *gin.Context) {
	u := middleware.GetUser(c)
	format, ok := bibgen.ParseFormat(c.Query("format"))
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{"error": "unsupported format; expected one of " + bibgen.SupportedFormats})
		return
	}
	tag, err := db.GetTagByID(u.Email, c.Param("tagId"))
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("tagBib: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load tag"})
		return
	}
	if tag == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "tag not found"})
		return
	}
	docs, err := db.ListDocumentsForCitationByTag(u.Email, tag.ID)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("tagBib: documents: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load documents"})
		return
	}
	if len(docs) == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "no papers carry this tag"})
		return
	}
	AssignCitationKeys(u.Email, docs)
	out, err := bibgen.Render(bibgen.FromDocuments(docs), format)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("tagBib: render: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to render bibliography"})
		return
	}
	writeBibliography(c, out, format, tag.Name)
}

// selectionBibHandler renders a bibliography of the selected papers, in the
// same formats as a collection's export. POST, because a selection's ids do
// not fit in a URL.
func selectionBibHandler(c *gin.Context) {
	u := middleware.GetUser(c)
	format, ok := bibgen.ParseFormat(c.Query("format"))
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{"error": "unsupported format; expected one of " + bibgen.SupportedFormats})
		return
	}
	var body struct {
		DocIDs []string `json:"doc_ids"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || len(body.DocIDs) == 0 || len(body.DocIDs) > maxBulkDocs {
		c.JSON(http.StatusBadRequest, gin.H{"error": "doc_ids must list between 1 and 5000 papers"})
		return
	}
	docs, err := db.ListDocumentsForCitationByIDs(u.Email, body.DocIDs)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("selectionBib: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load documents"})
		return
	}
	if len(docs) == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "none of the selected papers can be exported"})
		return
	}
	AssignCitationKeys(u.Email, docs)
	out, err := bibgen.Render(bibgen.FromDocuments(docs), format)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("selectionBib: render: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to render bibliography"})
		return
	}
	writeBibliography(c, out, format, "selection")
}

// bulkTagsHandler adds and removes tags across the selected papers, leaving
// every other tag on them alone.
func bulkTagsHandler(c *gin.Context) {
	u := middleware.GetUser(c)
	var body struct {
		DocIDs []string `json:"doc_ids"`
		Add    []string `json:"add"`
		Remove []string `json:"remove"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || len(body.DocIDs) == 0 || len(body.DocIDs) > maxBulkDocs {
		c.JSON(http.StatusBadRequest, gin.H{"error": "doc_ids must list between 1 and 5000 papers"})
		return
	}
	if len(body.Add) == 0 && len(body.Remove) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "nothing to add or remove"})
		return
	}
	updated, err := db.UpdateTagsForDocuments(u.Email, body.DocIDs, body.Add, body.Remove)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("bulkTags: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to update tags"})
		return
	}
	if updated == 0 {
		c.JSON(http.StatusForbidden, gin.H{"error": "no documents updated"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ok", "updated": updated})
}

// bulkReadLaterHandler puts the selected papers on, or takes them off, the
// read-later shelf.
func bulkReadLaterHandler(c *gin.Context) {
	u := middleware.GetUser(c)
	var body struct {
		DocIDs    []string `json:"doc_ids"`
		ReadLater bool     `json:"read_later"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || len(body.DocIDs) == 0 || len(body.DocIDs) > maxBulkDocs {
		c.JSON(http.StatusBadRequest, gin.H{"error": "doc_ids must list between 1 and 5000 papers"})
		return
	}
	updated := 0
	for _, id := range body.DocIDs {
		if err := db.SetReadLater(id, u.Email, body.ReadLater); err == nil {
			updated++
		}
	}
	if updated == 0 {
		c.JSON(http.StatusForbidden, gin.H{"error": "no documents updated"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ok", "updated": updated})
}
