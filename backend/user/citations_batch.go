package user

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/bibgen"
	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/middleware"
)

// maxCitationBatch bounds one request. A long thesis cites a few hundred
// papers; the add-ins split anything larger.
const maxCitationBatch = 500

// citationsCSLHandler returns CSL-JSON for a set of documents, keyed by
// document id: what the Word and Google Docs add-ins need to (re)render every
// citation in a document in one round trip.
//
// Ids the caller cannot read — trashed, deleted, or owned by someone who never
// shared them, as happens when a co-author opens the document — come back
// under "missing" rather than failing the batch. The add-ins keep the CSL they
// stored in the document for those, so a citation never goes blank.
func citationsCSLHandler(c *gin.Context) {
	user := middleware.GetUser(c)

	var body struct {
		IDs []string `json:"ids"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "expected {\"ids\": [...]}"})
		return
	}
	if len(body.IDs) > maxCitationBatch {
		c.JSON(http.StatusBadRequest, gin.H{"error": "too many ids in one request"})
		return
	}

	seen := make(map[string]bool, len(body.IDs))
	docs := make([]db.Document, 0, len(body.IDs))
	missing := []string{}
	for _, id := range body.IDs {
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		if checkDocAccess(user.Email, id) == "" {
			missing = append(missing, id)
			continue
		}
		doc, err := db.GetDocument(id)
		if err != nil || doc == nil {
			missing = append(missing, id)
			continue
		}
		docs = append(docs, *doc)
	}

	AssignCitationKeys(user.Email, docs)

	// Retractions and published versions, for the pane to warn about. A
	// failure here costs the warnings, not the citations.
	ids := make([]string, len(docs))
	for i, d := range docs {
		ids[i] = d.ID
	}
	notices, err := db.CitationNotices(ids)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("citationsCSL notices: %v", err)
		notices = nil
	}

	type entry struct {
		DocID string         `json:"doc_id"`
		CSL   bibgen.CSLItem `json:"csl"`
		db.PaperNotices
	}
	items := make([]entry, 0, len(docs))
	for _, d := range docs {
		item := bibgen.FromDocument(d).CSL()
		// The add-ins store every item inside the document they cite it
		// from, where Google Docs allows 500 KB in all; no style prints an
		// abstract, so it would only spend that budget.
		item.Abstract = ""
		items = append(items, entry{DocID: d.ID, CSL: item, PaperNotices: notices[d.ID]})
	}

	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"items": items, "missing": missing})
}
