package admin

import (
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/ext"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/logsafe"
	"github.com/Jumpst3r/amberglow/backend/middleware"
	"github.com/Jumpst3r/amberglow/backend/secevent"
	"github.com/Jumpst3r/amberglow/backend/user"
)

func registerUserRoutes(r *gin.RouterGroup) {
	r.GET("/users-overview", usersOverviewHandler)
	r.GET("/users/:id/detail", userDetailHandler)
	r.POST("/users/:id/approve", approveUserHandler)
	r.POST("/users/:id/reject", rejectUserHandler)
	r.POST("/users/:id/suspend", suspendUserHandler)
	r.POST("/users/:id/unsuspend", unsuspendUserHandler)
	r.POST("/users/:id/revoke-sessions", revokeUserSessionsHandler)
	r.PUT("/users/:id/limits", setUserLimitsHandler)
	r.GET("/users/:id/export", exportUserHandler)
	r.DELETE("/users/:id", deleteUserHandler)
	r.GET("/invites", listInvitesHandler)
	r.POST("/invites", createInviteHandler)
	r.POST("/invites/:id/revoke", revokeInviteHandler)
	r.GET("/audit", auditHandler)
	r.GET("/security-events", securityEventsHandler)
}

// audit records an action, logging (never failing on) a write error.
//
// It is also a security event, which adds where the admin acted from.
// Account actions name the affected account as the event's subject; the
// detail stays in admin_audit only, since it can hold text the admin typed (a
// rejection reason).
func audit(c *gin.Context, action, target string, detail map[string]any) {
	actor := ""
	if u := middleware.GetUser(c); u != nil {
		actor = u.Email
	}
	if err := db.RecordAdminAction(actor, action, target, detail); err != nil {
		logging.Ctx(c.Request.Context()).Errorf("admin audit %s %s: %v", action, target, err)
	}
	ev := secevent.Event{Type: secevent.AdminPrefix + action, Target: target, Actor: actor}
	if strings.HasPrefix(action, "user.") {
		ev.Subject, ev.Target = target, ""
	}
	secevent.Record(c, ev)
}

func intQuery(c *gin.Context, key string, def int) int {
	n, err := strconv.Atoi(c.Query(key))
	if err != nil {
		return def
	}
	return n
}

func usersOverviewHandler(c *gin.Context) {
	page, err := db.ListUsersOverview(intQuery(c, "limit", 0), intQuery(c, "offset", 0))
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("users-overview: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list users"})
		return
	}
	if ext.Consent != nil {
		for i := range page.Users {
			r := &page.Users[i]
			if r.ConsentOutstanding, r.ConsentAcceptedAt, err = ext.Consent.Status(r.UserID); err != nil {
				logging.Ctx(c.Request.Context()).Errorf("users-overview: consent for a user: %v", err)
				c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list users"})
				return
			}
		}
	}
	c.JSON(http.StatusOK, page)
}

func userDetailHandler(c *gin.Context) {
	d, err := db.GetAdminUserDetail(c.Param("id"))
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("user-detail: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load user"})
		return
	}
	if d == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "user not found"})
		return
	}
	c.JSON(http.StatusOK, d)
}

// targetUser reads :id and refuses admin accounts for actions that would lock
// the admin out: their access comes from ADMIN_USERS, not from these states.
func targetUser(c *gin.Context, refuseAdmin bool) (string, bool) {
	id := c.Param("id")
	if id == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "user id is required"})
		return "", false
	}
	if refuseAdmin && middleware.ResolveRole(id) == "admin" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "not allowed on an admin account"})
		return "", false
	}
	return id, true
}

// stateError maps a lifecycle error to a response.
func stateError(c *gin.Context, op string, err error) {
	switch {
	case errors.Is(err, db.ErrUserNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "user not found"})
	case errors.Is(err, db.ErrNotPending):
		c.JSON(http.StatusConflict, gin.H{"error": "user is not waiting for approval"})
	case errors.Is(err, db.ErrNotApproved):
		c.JSON(http.StatusConflict, gin.H{"error": "user is not approved"})
	case errors.Is(err, db.ErrNotSuspended):
		c.JSON(http.StatusConflict, gin.H{"error": "user is not suspended"})
	default:
		logging.Ctx(c.Request.Context()).Errorf("%s: %v", op, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to " + op})
	}
}

func approveUserHandler(c *gin.Context) {
	id, ok := targetUser(c, false)
	if !ok {
		return
	}
	prev, _ := db.GetUserStatus(id)
	// Where the deployment asks accounts to accept its legal documents
	// (ext.Consent), a new sign-up is approved only once it has: the API would
	// refuse it anyway, and the approval email would point at a screen it
	// cannot get past.
	if prev == db.UserStatusPending && ext.Consent != nil {
		if outstanding, _, err := ext.Consent.Status(id); err != nil {
			stateError(c, "approve user", err)
			return
		} else if outstanding {
			c.JSON(http.StatusConflict, gin.H{"error": "this person has not accepted the Terms of Use yet", "code": "consent_outstanding"})
			return
		}
	}
	if err := db.ApproveUser(id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			err = db.ErrUserNotFound
		}
		stateError(c, "approve user", err)
		return
	}
	audit(c, "user.approve", id, map[string]any{"from": prev})
	// Only a first approval is news to the person; lifting a suspension or
	// reversing a denial is said by the app simply working again.
	if prev == db.UserStatusPending {
		if err := db.NotifyUser(id, db.NotifyAccountApproved, nil); err != nil {
			logging.Ctx(c.Request.Context()).Errorf("approve-user notify %s: %v", id, err)
		}
	}
	c.JSON(http.StatusOK, gin.H{"status": db.UserStatusApproved, "user_id": id})
}

// rejectUserHandler denies a pending signup request, optionally with a reason
// the person sees on the "not approved" screen. The account keeps its row, so
// signing in again does not re-queue it; it can still be approved later.
func rejectUserHandler(c *gin.Context) {
	id, ok := targetUser(c, true)
	if !ok {
		return
	}
	var body struct {
		Reason string `json:"reason"`
	}
	_ = c.ShouldBindJSON(&body) // the body is optional
	if err := db.RejectUser(id, body.Reason); err != nil {
		stateError(c, "reject user", err)
		return
	}
	audit(c, "user.reject", id, map[string]any{"reason": body.Reason})
	c.JSON(http.StatusOK, gin.H{"status": db.UserStatusRejected, "user_id": id})
}

func suspendUserHandler(c *gin.Context) {
	id, ok := targetUser(c, true)
	if !ok {
		return
	}
	if err := db.SuspendUser(id); err != nil {
		stateError(c, "suspend user", err)
		return
	}
	audit(c, "user.suspend", id, nil)
	c.JSON(http.StatusOK, gin.H{"status": db.UserStatusSuspended, "user_id": id})
}

func unsuspendUserHandler(c *gin.Context) {
	id, ok := targetUser(c, false)
	if !ok {
		return
	}
	if err := db.UnsuspendUser(id); err != nil {
		stateError(c, "unsuspend user", err)
		return
	}
	audit(c, "user.unsuspend", id, nil)
	c.JSON(http.StatusOK, gin.H{"status": db.UserStatusApproved, "user_id": id})
}

// revokeUserSessionsHandler signs an account out everywhere: browser sessions
// and MCP tokens (token generation bump), extension keys and bibliography
// feed links (deleted, as they carry no generation). The account stays usable;
// the person signs in again.
func revokeUserSessionsHandler(c *gin.Context) {
	id, ok := targetUser(c, true)
	if !ok {
		return
	}
	if err := db.BumpTokenVersion(id); err != nil {
		stateError(c, "revoke sessions", err)
		return
	}
	ext, err := db.DeleteExtensionTokensForUser(id)
	if err != nil {
		stateError(c, "revoke extension keys", err)
		return
	}
	feeds, err := db.DeleteBibFeedsForUser(id)
	if err != nil {
		stateError(c, "revoke bibliography links", err)
		return
	}
	// Connected MCP apps are already stopped by the bumped generation;
	// deleting them keeps the account's settings from listing them.
	apps, err := db.DeleteMCPOAuthGrantsForUser(id)
	if err != nil {
		stateError(c, "disconnect MCP apps", err)
		return
	}
	audit(c, "user.revoke_sessions", id, map[string]any{"extension_tokens": ext, "bib_feeds": feeds, "mcp_apps": apps})
	c.JSON(http.StatusOK, gin.H{"status": "revoked", "extension_tokens_revoked": ext, "bib_feeds_revoked": feeds, "mcp_apps_revoked": apps})
}

func setUserLimitsHandler(c *gin.Context) {
	id, ok := targetUser(c, false)
	if !ok {
		return
	}
	var body db.UserLimits
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid limits"})
		return
	}
	if (body.StorageLimitBytes != nil && *body.StorageLimitBytes < 0) || (body.MonthlyAICredits != nil && *body.MonthlyAICredits < 0) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "limits cannot be negative"})
		return
	}
	if err := db.SetUserLimits(id, body); err != nil {
		stateError(c, "set limits", err)
		return
	}
	audit(c, "user.limits", id, map[string]any{"storage_limit_bytes": body.StorageLimitBytes, "monthly_ai_credits": body.MonthlyAICredits})
	c.JSON(http.StatusOK, body)
}

func exportUserHandler(c *gin.Context) {
	id, ok := targetUser(c, false)
	if !ok {
		return
	}
	u, err := db.GetUserByID(id)
	if err != nil || u == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "user not found"})
		return
	}
	audit(c, "user.export", id, nil)
	user.WriteAccountExport(c, id, u.DisplayName)
}

// deleteUserHandler permanently deletes an account and its data, the same
// path as a user deleting themselves. The caller must echo the id in
// ?confirm= so a stray request cannot do it.
func deleteUserHandler(c *gin.Context) {
	id, ok := targetUser(c, true)
	if !ok {
		return
	}
	if c.Query("confirm") != id {
		c.JSON(http.StatusBadRequest, gin.H{"error": "confirm must repeat the user id"})
		return
	}
	if u, err := db.GetUserByID(id); err != nil || u == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "user not found"})
		return
	}
	if err := user.DeleteAccount(id); err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	audit(c, "user.delete", id, nil)
	c.JSON(http.StatusOK, gin.H{"status": "deleted", "user_id": id})
}

func listInvitesHandler(c *gin.Context) {
	links, err := db.ListInviteLinks()
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("invites: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list invite links"})
		return
	}
	c.JSON(http.StatusOK, links)
}

func createInviteHandler(c *gin.Context) {
	var body db.NewInviteLink
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid invite"})
		return
	}
	if body.ExpiresAt != nil && body.ExpiresAt.Before(time.Now()) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "expiry is in the past"})
		return
	}
	link, err := db.CreateInviteLink(body)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("create invite: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create invite link"})
		return
	}
	audit(c, "invite.create", strconv.FormatInt(link.ID, 10), map[string]any{"label": link.Label, "expires_at": link.ExpiresAt, "max_uses": link.MaxUses})
	c.JSON(http.StatusOK, link)
}

func revokeInviteHandler(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid invite id"})
		return
	}
	link, err := db.RevokeInviteLink(id)
	if errors.Is(err, db.ErrInviteNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": "invite not found"})
		return
	}
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("revoke invite: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to revoke invite link"})
		return
	}
	audit(c, "invite.revoke", c.Param("id"), map[string]any{"label": link.Label})
	c.JSON(http.StatusOK, link)
}

func auditHandler(c *gin.Context) {
	entries, total, err := db.ListAdminActions(c.Query("target"), intQuery(c, "limit", 100), intQuery(c, "offset", 0))
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("audit: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load the action log"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"entries": entries, "total": total})
}

// securityEventsHandler lists the security event log, newest first. ?user=
// takes an account key and is reduced to its reference here, so the caller
// never has to compute it; ?ref= takes a reference as it appears in logs.
func securityEventsHandler(c *gin.Context) {
	ref := strings.TrimSpace(c.Query("ref"))
	if key := strings.TrimSpace(c.Query("user")); key != "" {
		ref = logsafe.User(key)
	}
	entries, total, err := db.ListSecurityEvents(ref, intQuery(c, "limit", 100), intQuery(c, "offset", 0))
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("security events: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load security events"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"entries": entries, "total": total, "ref": ref})
}

const selfAudited = "admin.self_audited"

// SelfAudited says the handler of c has written its own action log entry, so
// the request is not logged a second time. A deployment's admin routes use it.
func SelfAudited(c *gin.Context) { c.Set(selfAudited, true) }

// auditMutations logs every successful admin write that does not log itself:
// maintenance jobs, document edits, taxonomy changes, metric resets. The
// account and invite handlers record richer entries of their own, as does any
// that calls SelfAudited.
func auditMutations() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Next()
		if c.Request.Method == http.MethodGet || c.Writer.Status() >= 400 || c.GetBool(selfAudited) {
			return
		}
		route := c.FullPath()
		if strings.Contains(route, "/admin/users/") || strings.Contains(route, "/admin/invites") {
			return
		}
		target := c.Param("id")
		if target == "" {
			target = c.Param("metric")
		}
		if target == "" {
			target = c.Param("kind")
		}
		audit(c, c.Request.Method+" "+strings.TrimPrefix(route, "/api/admin"), target, nil)
	}
}
