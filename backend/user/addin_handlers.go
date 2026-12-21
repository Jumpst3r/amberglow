package user

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/middleware"
	"github.com/Jumpst3r/amberglow/backend/secevent"
)

// The Word add-in's own routes, beside search and
// /citations/csl. Their keys carry the citations:read scope only.

// maxRecentCitable bounds GET /citations/recent.
const maxRecentCitable = 50

// recentCitableHandler lists the papers added to the library most recently,
// as search hits: what the citation pane shows before anything is typed.
func recentCitableHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	limit := 10
	if v := c.Query("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			limit = min(n, maxRecentCitable)
		}
	}
	hits, err := db.RecentDocuments(user.Email, limit)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("recentCitable: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list papers"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"hits": hits})
}

// maxCitableIndex bounds GET /citations/index. A larger library is still
// searchable: the pane falls back to /search when the index is truncated.
const maxCitableIndex = 5000

// citableIndexHandler sends the bibliographic fields of the whole library,
// once, so the citation pane can search it locally as the person types.
func citableIndexHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	entries, err := db.CitableIndex(user.Email, maxCitableIndex+1)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("citableIndex: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list papers"})
		return
	}
	truncated := len(entries) > maxCitableIndex
	if truncated {
		entries = entries[:maxCitableIndex]
	}
	c.Header("Cache-Control", "private, no-store")
	c.JSON(http.StatusOK, gin.H{"entries": entries, "truncated": truncated})
}

// revokeOwnAddinKeyHandler deletes the extension key the request was made
// with, so "Disconnect" in an add-in leaves no working key in the host's
// storage. Only an extension principal can call it, and only on itself.
func revokeOwnAddinKeyHandler(c *gin.Context) {
	ext := middleware.GetExtensionAuth(c)
	if ext == nil || ext.TokenID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "only an add-in key can revoke itself; manage keys in Settings"})
		return
	}
	user := middleware.GetUser(c)
	err := db.DeleteExtensionToken(ext.TokenID, user.Email)
	switch {
	case err == nil:
		secevent.Record(c, secevent.Event{Type: secevent.ExtensionKeyRevoked, Subject: user.Email, Target: ext.TokenID})
	case errors.Is(err, db.ErrExtensionTokenNotFound):
		// Already gone: the caller's goal is met.
	default:
		// A failed delete leaves the key working: say so, so the add-in
		// does not report a disconnect that did not happen.
		logging.Ctx(c.Request.Context()).Errorf("revokeOwnAddinKey: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to revoke key"})
		return
	}
	c.Status(http.StatusNoContent)
}
