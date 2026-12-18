package user

import (
	"net/http"
	"sort"
	"strconv"
	"time"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/middleware"
	"github.com/gin-gonic/gin"
)

// The inbox is mostly a thin read over collection_activity: what other people
// did in the collections you own or joined, which is already recorded for the
// collection's own activity list. Events addressed to one account and to no
// collection (approved, someone waiting, budget warning) come from
// user_notifications and are merged in.

// notificationFetchLimit caps how many entries one request may pull back.
const notificationFetchLimit = 100

// RegisterNotificationRoutes adds the notification inbox endpoints.
func RegisterNotificationRoutes(r *gin.RouterGroup) {
	r.GET("/notifications", listNotificationsHandler)
	r.POST("/notifications/seen", markNotificationsSeenHandler)
	r.POST("/notifications/clear", clearNotificationsHandler)
}

// notification is an activity entry enriched with the collection's display
// name and whether it arrived after the user last opened the inbox.
type notification struct {
	db.ActivityEntry
	CollectionName string `json:"collection_name"`
	Unread         bool   `json:"unread"`
}

// listNotificationsHandler returns the inbox: recent activity by other people
// across the collections the user owns or is a member of, plus the unread
// count, which is computed in the database so it stays right past the page
// this request returns.
func listNotificationsHandler(c *gin.Context) {
	u := middleware.GetUser(c)

	limit := 40
	if l := c.Query("limit"); l != "" {
		if n, err := strconv.Atoi(l); err == nil && n > 0 && n <= notificationFetchLimit {
			limit = n
		}
	}

	clearedAt, err := db.GetNotificationsClearedAt(u.Email)
	if err != nil {
		// Without the marker the inbox shows entries the user cleared, which
		// is better than showing nothing.
		logging.Ctx(c.Request.Context()).Errorf("notifications: GetNotificationsClearedAt error: %v", err)
		clearedAt = time.Time{}
	}

	entries, err := db.ListNotificationsForUser(u.Email, limit, clearedAt)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("notifications: ListNotificationsForUser error: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list notifications"})
		return
	}

	seenAt, err := db.GetNotificationsSeenAt(u.Email)
	if err != nil {
		// A missing read-marker only costs a wrong unread count, so serve the
		// feed rather than failing the whole request.
		logging.Ctx(c.Request.Context()).Errorf("notifications: GetNotificationsSeenAt error: %v", err)
		seenAt = time.Time{}
	}
	// Cleared entries are not listed, so they cannot count as unread either.
	if clearedAt.After(seenAt) {
		seenAt = clearedAt
	}

	unreadCount, err := db.CountNotificationsSince(u.Email, seenAt)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("notifications: CountNotificationsSince error: %v", err)
		unreadCount = 0
	}

	// Resolve each collection's display name once, not once per entry.
	colNames := map[string]string{}
	for _, e := range entries {
		if _, done := colNames[e.CollectionID]; done {
			continue
		}
		name := ""
		if col, err := db.GetCollectionByID(e.CollectionID); err == nil && col != nil {
			name = col.Name
		}
		colNames[e.CollectionID] = name
	}

	out := make([]notification, 0, len(entries))
	for _, e := range entries {
		out = append(out, notification{
			ActivityEntry:  e,
			CollectionName: colNames[e.CollectionID],
			Unread:         seenAt.IsZero() || e.CreatedAt.After(seenAt),
		})
	}

	// Notifications addressed to this account (approval, signups waiting,
	// budget warnings) share the feed, newest first with the rest.
	direct, err := db.ListDirectNotifications(u.Email, limit, clearedAt)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("notifications: ListDirectNotifications error: %v", err)
	}
	// Sign-up notices name the account, which they store by id only.
	namer := newAccountNamer(db.GetUserByID)
	for _, d := range direct {
		out = append(out, notification{
			ActivityEntry: db.ActivityEntry{
				ID:        "direct-" + strconv.FormatInt(d.ID, 10),
				Action:    d.Kind,
				Detail:    namer.withAccountName(d.Kind, d.Detail),
				CreatedAt: d.CreatedAt,
			},
			Unread: seenAt.IsZero() || d.CreatedAt.After(seenAt),
		})
	}
	if len(direct) > 0 {
		sort.SliceStable(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
		if len(out) > limit {
			out = out[:limit]
		}
		if n, err := db.CountDirectNotificationsSince(u.Email, seenAt); err == nil {
			unreadCount += n
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"notifications": out,
		"unread_count":  unreadCount,
	})
}

// markNotificationsSeenHandler moves the read-marker forward, clearing the
// unread badge. The client sends the timestamp of the newest entry it actually
// rendered so that anything logged mid-request stays unread.
func markNotificationsSeenHandler(c *gin.Context) {
	u := middleware.GetUser(c)

	var body struct {
		SeenAt time.Time `json:"seen_at"`
	}
	// An absent or unparseable body means "everything up to now".
	if err := c.ShouldBindJSON(&body); err != nil || body.SeenAt.IsZero() {
		body.SeenAt = time.Now()
	}
	// A clock-skewed client must not mark future activity as already read.
	if body.SeenAt.After(time.Now()) {
		body.SeenAt = time.Now()
	}

	if err := db.SetNotificationsSeenAt(u.Email, body.SeenAt); err != nil {
		logging.Ctx(c.Request.Context()).Errorf("notifications: SetNotificationsSeenAt error: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to save"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"seen_at": body.SeenAt})
}

// clearNotificationsHandler empties the inbox for this user: every entry up to
// the given instant stops being listed and counts as read. The client sends
// the newest entry it rendered, so anything logged mid-request still arrives.
// Collection activity itself is untouched — other members still see it.
func clearNotificationsHandler(c *gin.Context) {
	u := middleware.GetUser(c)

	var body struct {
		ClearedAt time.Time `json:"cleared_at"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || body.ClearedAt.IsZero() {
		body.ClearedAt = time.Now()
	}
	if body.ClearedAt.After(time.Now()) {
		body.ClearedAt = time.Now()
	}

	if err := db.ClearNotifications(u.Email, body.ClearedAt); err != nil {
		logging.Ctx(c.Request.Context()).Errorf("notifications: ClearNotifications error: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to clear"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"cleared_at": body.ClearedAt})
}
