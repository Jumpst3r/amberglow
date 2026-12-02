package user

import (
	"net/http"
	"strings"

	"github.com/Jumpst3r/amberglow/backend/authz"
	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/middleware"
	"github.com/gin-gonic/gin"
)

// checkDocAccess verifies the current user can access a document and returns
// the permission level: "owner", "read", "write", or "" if no access.
// checkDocAccess gathers the facts about a document and asks the authz package
// what the caller may do with it. It returns the empty string when the caller
// may not know the document exists, which handlers render as 404 so IDs cannot
// be enumerated.
//
// Admin is not considered here: these are the user-facing routes, and the admin
// console has its own gated surface.
func checkDocAccess(userEmail, docID string) string {
	return string(documentAccess(authz.Subject{UserID: userEmail}, docID))
}

// documentAccess is the shared lookup behind every document permission check.
func documentAccess(subject authz.Subject, docID string) authz.Access {
	// One query for every fact the rule needs (db.GetDocumentAccessFacts).
	f, err := db.GetDocumentAccessFacts(docID, subject.UserID)
	if err != nil {
		return authz.None
	}
	// A trashed document is out of reach for everyone, owner included: this is
	// the one check every access-gated read path shares, so gating it here is
	// what keeps a paper in the trash out of the reader, the exports, the
	// highlights and the per-paper chat. The trash's own handlers load the row
	// directly, because they are the routes that are supposed to see it.
	if f.Deleted {
		return authz.None
	}
	facts := authz.DocumentFacts{OwnerID: f.OwnerID, MemberPermission: f.MemberPermission}
	if f.OwnsCollection {
		facts.CollectionOwnerID = subject.UserID
	}
	return authz.DocumentAccess(subject, facts)
}

// listHighlightsHandler returns all highlights for a document.
// Query param: document_id (required).
func listHighlightsHandler(c *gin.Context) {
	u := middleware.GetUser(c)
	docID := c.Query("document_id")
	if docID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "document_id is required"})
		return
	}

	access := checkDocAccess(u.Email, docID)
	if access == "" {
		c.JSON(http.StatusNotFound, gin.H{"error": "document not found"})
		return
	}

	var highlights []db.Highlight
	var err error
	if access == "owner" {
		// Owner sees only their own highlights (preserving existing behavior).
		highlights, err = db.ListHighlightsByDocument(docID, u.Email)
	} else {
		// Shared access: show all users' highlights.
		highlights, err = db.ListHighlightsByDocumentAllUsers(docID)
	}
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("list highlights: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list highlights"})
		return
	}
	if highlights == nil {
		highlights = []db.Highlight{}
	}
	c.JSON(http.StatusOK, highlights)
}

// createHighlightHandler saves a new user highlight on a PDF.
func createHighlightHandler(c *gin.Context) {
	u := middleware.GetUser(c)
	var body struct {
		DocumentID    string `json:"document_id"`
		SelectedText  string `json:"selected_text"`
		Color         string `json:"color"`
		Style         string `json:"style"`
		Note          string `json:"note"`
		PageNumber    int    `json:"page_number"`
		ContextBefore string `json:"context_before"`
		ContextAfter  string `json:"context_after"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request"})
		return
	}
	if strings.TrimSpace(body.SelectedText) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "selected_text is required"})
		return
	}

	access := checkDocAccess(u.Email, body.DocumentID)
	if access == "" || access == "read" {
		c.JSON(http.StatusNotFound, gin.H{"error": "document not found"})
		return
	}

	h := &db.Highlight{
		UserID:        u.Email,
		DocumentID:    body.DocumentID,
		SelectedText:  strings.TrimSpace(body.SelectedText),
		Color:         body.Color,
		Style:         body.Style,
		Note:          body.Note,
		PageNumber:    body.PageNumber,
		ContextBefore: body.ContextBefore,
		ContextAfter:  body.ContextAfter,
		UserName:      u.Name,
		UserAvatar:    u.AvatarURL,
	}
	if err := db.CreateHighlight(h); err != nil {
		logging.Ctx(c.Request.Context()).Errorf("create highlight: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create highlight"})
		return
	}

	// Log activity if this is a shared document (not owned by the current user).
	if access == "write" {
		col, _ := db.GetCollectionForDocument(body.DocumentID)
		if col != nil {
			doc, _ := db.GetDocument(body.DocumentID)
			docName := ""
			if doc != nil {
				docName = doc.Description
			}
			truncated := body.SelectedText
			if len(truncated) > 80 {
				truncated = truncated[:80] + "..."
			}
			_ = db.InsertActivity(col.ID, u.Email, u.Name, u.AvatarURL, "highlight_created", map[string]any{
				"document_id":   body.DocumentID,
				"document_name": docName,
				"selected_text": truncated,
				"color":         body.Color,
			})
		}
	}

	c.JSON(http.StatusCreated, h)
}

// updateHighlightHandler updates the color, style and/or note of an existing
// highlight. Fields absent from the body are left untouched, so the viewer can
// recolour an annotation without resending its note (and vice versa).
func updateHighlightHandler(c *gin.Context) {
	u := middleware.GetUser(c)
	id := c.Param("id")
	var body struct {
		Color *string `json:"color"`
		Style *string `json:"style"`
		Note  *string `json:"note"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request"})
		return
	}
	h, err := db.UpdateHighlight(id, u.Email, db.HighlightPatch{
		Color: body.Color,
		Style: body.Style,
		Note:  body.Note,
	})
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("update highlight: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to update highlight"})
		return
	}
	if h == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "highlight not found"})
		return
	}
	c.JSON(http.StatusOK, h)
}

// deleteHighlightHandler removes a highlight owned by the current user.
func deleteHighlightHandler(c *gin.Context) {
	u := middleware.GetUser(c)
	id := c.Param("id")
	if err := db.DeleteHighlight(id, u.Email); err != nil {
		logging.Ctx(c.Request.Context()).Errorf("delete highlight: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to delete highlight"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}
