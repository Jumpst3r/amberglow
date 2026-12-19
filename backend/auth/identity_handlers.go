package auth

import (
	"errors"
	"net/http"
	"sort"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/logsafe"
	"github.com/Jumpst3r/amberglow/backend/middleware"
	"github.com/Jumpst3r/amberglow/backend/secevent"
)

// listIdentitiesHandler returns the account's sign-in methods, the providers
// it could still connect, and its notification address settings.
func listIdentitiesHandler(c *gin.Context) {
	user := sessionUser(c)
	if user == nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "not authenticated"})
		return
	}
	ids, err := db.ListIdentities(user.Email)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("auth: listing identities for %q: %v", logsafe.User(user.Email), err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list sign-in methods"})
		return
	}
	acct, err := db.GetAccountEmail(user.Email)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("auth: reading account email for %q: %v", logsafe.User(user.Email), err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read account email"})
		return
	}
	seen := map[string]bool{}
	verified := []string{}
	for _, i := range ids {
		if i.EmailVerified && i.Email != "" && !seen[i.Email] {
			seen[i.Email] = true
			verified = append(verified, i.Email)
		}
	}
	sort.Strings(verified)
	c.JSON(http.StatusOK, gin.H{
		"identities":          ids,
		"available_providers": providerNames(),
		"account_email":       acct,
		"verified_emails":     verified,
	})
}

func unlinkIdentityHandler(c *gin.Context) {
	user := sessionUser(c)
	if user == nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "not authenticated"})
		return
	}
	err := db.UnlinkIdentity(user.Email, c.Param("provider"))
	switch {
	case errors.Is(err, db.ErrLastIdentity):
		c.JSON(http.StatusConflict, gin.H{"error": "connect another sign-in method before removing this one", "code": "last_identity"})
	case errors.Is(err, db.ErrIdentityNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "sign-in method not connected"})
	case err != nil:
		logging.Ctx(c.Request.Context()).Errorf("auth: unlinking %s for %q: %v", c.Param("provider"), logsafe.User(user.Email), err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to remove sign-in method"})
	default:
		// The identity may be what made the account an admin.
		middleware.ForgetAdmin(user.Email)
		secevent.Record(c, secevent.Event{Type: secevent.IdentityRemoved, Subject: user.Email, Provider: c.Param("provider")})
		c.Status(http.StatusNoContent)
	}
}

type accountEmailRequest struct {
	Email       string `json:"email"`
	NotifyOptIn bool   `json:"notify_opt_in"`
}

func setAccountEmailHandler(c *gin.Context) {
	user := sessionUser(c)
	if user == nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "not authenticated"})
		return
	}
	var req accountEmailRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request"})
		return
	}
	err := db.SetAccountEmail(user.Email, req.Email, req.NotifyOptIn)
	switch {
	case errors.Is(err, db.ErrEmailNotVerified):
		c.JSON(http.StatusUnprocessableEntity, gin.H{"error": "choose an address verified by one of your sign-in methods", "code": "email_not_verified"})
		return
	case err != nil:
		logging.Ctx(c.Request.Context()).Errorf("auth: setting account email for %q: %v", logsafe.User(user.Email), err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to save email settings"})
		return
	}
	secevent.Record(c, secevent.Event{Type: secevent.AccountEmailSet, Subject: user.Email, Detail: map[string]any{"notify_opt_in": req.NotifyOptIn}})
	acct, err := db.GetAccountEmail(user.Email)
	if err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read email settings"})
		return
	}
	c.JSON(http.StatusOK, acct)
}
