package user

import (
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/logsafe"
	"github.com/Jumpst3r/amberglow/backend/middleware"
)

// Auto-delete: an account can ask for conversations it has not added to for
// three months to be deleted, except those with a live public link. Off until
// the reader turns it on.
//
//	GET  /api/user/preferences/auto-delete-conversations   {enabled, due}
//	PUT  /api/user/preferences/auto-delete-conversations   {enabled}

// conversationRetentionInterval is how often the old conversations of the
// accounts that asked for it are deleted.
const conversationRetentionInterval = time.Hour

// StartConversationRetention deletes old conversations every
// conversationRetentionInterval until stop is closed. The deletes are
// idempotent, so several processes may run it.
func StartConversationRetention(stop <-chan struct{}) {
	logging.GoForever("user.conversationRetention", func() {
		t := time.NewTicker(conversationRetentionInterval)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				sweepOldConversations()
			}
		}
	})
}

func sweepOldConversations() {
	accounts, err := db.ListAutoDeleteAccounts()
	if err != nil {
		logging.Errorf("[retention] listing accounts: %v", err)
		return
	}
	deleted := 0
	for _, userID := range accounts {
		n, err := db.PurgeOldConversations(userID)
		if err != nil {
			logging.Errorf("[retention] deleting old conversations of %s: %v", logsafe.User(userID), err)
			continue
		}
		deleted += n
	}
	if deleted > 0 {
		logging.Infof("[retention] deleted %d old conversation(s)", deleted)
	}
}

// getAutoDeleteConversationsHandler returns the setting, and how many
// conversations turning it on would delete right away ("due"), so the settings
// page can say so before it happens.
func getAutoDeleteConversationsHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	on, err := db.GetAutoDeleteConversations(user.Email)
	due := 0
	if err == nil {
		due, err = db.CountOldConversations(user.Email)
	}
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("[retention] loading the setting of %s: %v", logsafe.User(user.Email), err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load the setting"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"enabled": on, "due": due})
}

// putAutoDeleteConversationsHandler saves the setting. Turning it on deletes
// what is already old at once, and "deleted" says how many that was.
//
// The field is a pointer so that a body which forgets it is rejected: nothing
// is deleted by omission.
func putAutoDeleteConversationsHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	var body struct {
		Enabled *bool `json:"enabled"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || body.Enabled == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "enabled must be true or false"})
		return
	}
	if err := db.SetAutoDeleteConversations(user.Email, *body.Enabled); err != nil {
		logging.Ctx(c.Request.Context()).Errorf("[retention] saving the setting of %s: %v", logsafe.User(user.Email), err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to save the setting"})
		return
	}
	deleted := 0
	if *body.Enabled {
		var err error
		if deleted, err = db.PurgeOldConversations(user.Email); err != nil {
			// The setting is saved; the next sweep deletes them.
			logging.Ctx(c.Request.Context()).Errorf("[retention] deleting old conversations of %s: %v", logsafe.User(user.Email), err)
		}
	}
	c.JSON(http.StatusOK, gin.H{"enabled": *body.Enabled, "deleted": deleted})
}
