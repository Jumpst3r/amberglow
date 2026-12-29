package user

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/jobevents"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/logsafe"
	"github.com/Jumpst3r/amberglow/backend/middleware"
)

// ── Collections kept out of discovery (see db/discovery_excluded.go) ────────
//
//	GET /api/user/discovery-exclusions   {collections: [path, ...]}
//	PUT /api/user/discovery-exclusions   {collection, excluded} → the same list
//
// Topic watches and followed authors are the reader's own standing requests, so
// they keep running for an excluded collection.

type discoveryExclusionsResponse struct {
	Collections db.DiscoveryExclusions `json:"collections"`
}

func discoveryExclusionsHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	excluded, err := db.GetDiscoveryExclusions(user.Email)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("[discovery] reading exclusions for %s: %v", logsafe.User(user.Email), err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load the setting"})
		return
	}
	c.JSON(http.StatusOK, discoveryExclusionsResponse{Collections: excluded})
}

func putDiscoveryExclusionHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	var body struct {
		Collection string `json:"collection"`
		Excluded   *bool  `json:"excluded"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || body.Collection == "" || body.Excluded == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "collection and excluded are required"})
		return
	}
	excluded, err := db.SetDiscoveryExcluded(user.Email, body.Collection, *body.Excluded)
	if err != nil {
		if errors.Is(err, db.ErrCollectionNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "collection not found"})
			return
		}
		logging.Ctx(c.Request.Context()).Errorf("[discovery] saving an exclusion for %s/%q: %v", logsafe.User(user.Email), body.Collection, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to save the setting"})
		return
	}
	invalidateLibraryPicks(user.Email)
	jobevents.PublishTopic(jobevents.TopicDiscoveryPicks, user.Email)
	c.JSON(http.StatusOK, discoveryExclusionsResponse{Collections: excluded})
}

// respondNoFeed answers a feed request for a collection that has none, and
// reports whether err was that. The code tells the page an excluded collection
// from one that is gone.
func respondNoFeed(c *gin.Context, err error) bool {
	switch err {
	case errUnknownCollection:
		c.JSON(http.StatusNotFound, gin.H{"error": "that collection is not in your library"})
	case errExcludedCollection:
		c.JSON(http.StatusNotFound, gin.H{"error": "discovery is off for that collection", "code": "excluded"})
	default:
		return false
	}
	return true
}
