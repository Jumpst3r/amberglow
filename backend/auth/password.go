package auth

import (
	"crypto/sha256"
	"crypto/subtle"
	"net/http"
	"os"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/middleware"
	"github.com/Jumpst3r/amberglow/backend/secevent"
)

// Single-user sign-in. Without OAuth providers (see ConfigureProviders) the
// app has one account, OwnerID, and signs it in with the password set in
// AMBERGLOW_PASSWORD, or read from the file AMBERGLOW_PASSWORD_FILE names
// (a Docker secret).

// OwnerID is the account key of the single user.
const OwnerID = db.SingleUserID

// passwordDigest is the SHA-256 of the configured password, or nil when none
// is set. Comparing digests keeps the comparison constant-time whatever the
// length of the attempt.
var passwordDigest []byte

func initPassword() {
	passwordDigest = nil
	pw := os.Getenv("AMBERGLOW_PASSWORD")
	if path := os.Getenv("AMBERGLOW_PASSWORD_FILE"); path != "" {
		b, err := os.ReadFile(path)
		if err != nil {
			logging.Errorf("auth: reading AMBERGLOW_PASSWORD_FILE: %v", err)
			return
		}
		pw = strings.TrimRight(string(b), "\r\n")
	}
	if pw == "" {
		return
	}
	sum := sha256.Sum256([]byte(pw))
	passwordDigest = sum[:]
	// The single user runs the install: the admin console is theirs.
	middleware.GrantAdmin(OwnerID)
}

// SignInConfigured reports whether anyone can sign in: through an OAuth
// provider, or with the single user's password.
func SignInConfigured() bool { return HasProviders() || passwordDigest != nil }

// passwordMatches compares an attempt with the configured password.
func passwordMatches(attempt string) bool {
	if passwordDigest == nil {
		return false
	}
	sum := sha256.Sum256([]byte(attempt))
	return subtle.ConstantTimeCompare(sum[:], passwordDigest) == 1
}

// passwordLoginHandler signs the single user in. The rate limit in front of
// it (middleware.PasswordLoginLimit) is keyed by client address.
func passwordLoginHandler(c *gin.Context) {
	if HasProviders() {
		c.JSON(http.StatusNotFound, gin.H{"error": "password sign-in is not enabled"})
		return
	}
	var req struct {
		Password string `json:"password"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || !passwordMatches(req.Password) {
		secevent.Record(c, secevent.Event{Type: secevent.SignIn, Outcome: secevent.Failure, Provider: "password", Reason: "wrong_password"})
		c.JSON(http.StatusUnauthorized, gin.H{"error": "wrong password", "code": "wrong_password"})
		return
	}
	status, _, err := db.UpsertUser(OwnerID, OwnerID, true)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("auth: creating the owner account: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "sign-in failed"})
		return
	}
	const name = "Owner"
	if err := db.RecordSignIn(OwnerID, db.SignInProfile{DisplayName: name}, status == db.UserStatusApproved); err != nil {
		// Activity tracking is informational; never deny a login over it.
		logging.Ctx(c.Request.Context()).Errorf("auth: recording sign-in: %v", err)
	}
	if !issueSession(c, OwnerID, name, "", status) {
		return
	}
	secevent.Record(c, secevent.Event{Type: secevent.SignIn, Subject: OwnerID, Provider: "password"})
	c.JSON(http.StatusOK, gin.H{"status": status})
}

// passwordRoutes adds the password sign-in endpoint.
func passwordRoutes(r *gin.RouterGroup) {
	r.POST("/auth/password", middleware.RateLimiter(middleware.PasswordLoginLimit()), passwordLoginHandler)
}
