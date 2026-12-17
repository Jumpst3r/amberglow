package auth

import (
	"crypto/sha256"
	"crypto/subtle"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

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

// The per-address limit in front of the password sign-in
// (middleware.PasswordLoginLimit) does nothing against guesses spread over
// many addresses, so failed attempts also spend from one budget shared by
// every caller. The first passwordFreeFailures wrong passwords cost nothing;
// each one after that shuts the sign-in for twice as long as the last, up to
// passwordMaxBackoff. The count is forgotten after passwordFailureMemory with
// no failure, and on a successful sign-in.
//
// The cap is short on purpose: the budget is shared with the owner, and a
// long lock would let anyone keep them out.
const (
	passwordFreeFailures  = 10
	passwordMaxBackoff    = time.Minute
	passwordFailureMemory = 15 * time.Minute
)

// loginBackoff counts failed password attempts across all callers. It lives
// in this process: single-user mode runs one API process.
type loginBackoff struct {
	mu       sync.Mutex
	failures int
	last     time.Time
	until    time.Time
	now      func() time.Time
}

var passwordFailures = &loginBackoff{now: time.Now}

// wait is how long the sign-in stays shut, zero when it is open.
func (b *loginBackoff) wait() time.Duration {
	b.mu.Lock()
	defer b.mu.Unlock()
	if d := b.until.Sub(b.now()); d > 0 {
		return d
	}
	return 0
}

// fail records a wrong password.
func (b *loginBackoff) fail() {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now()
	if now.Sub(b.last) > passwordFailureMemory {
		b.failures = 0
	}
	b.failures++
	b.last = now
	if over := b.failures - passwordFreeFailures; over > 0 {
		d := passwordMaxBackoff
		if over <= 6 {
			d = min(time.Second<<(over-1), passwordMaxBackoff)
		}
		b.until = now.Add(d)
	}
}

// reset forgets the failures, after a successful sign-in.
func (b *loginBackoff) reset() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.failures, b.last, b.until = 0, time.Time{}, time.Time{}
}

// passwordLoginHandler signs the single user in. The rate limit in front of
// it (middleware.PasswordLoginLimit) is keyed by client address; the shared
// failed-attempt budget (passwordFailures) covers every address at once.
func passwordLoginHandler(c *gin.Context) {
	if HasProviders() {
		c.JSON(http.StatusNotFound, gin.H{"error": "password sign-in is not enabled"})
		return
	}
	// While the sign-in is shut no attempt is checked, right or wrong.
	if d := passwordFailures.wait(); d > 0 {
		c.Header("Retry-After", strconv.Itoa(int((d+time.Second-1)/time.Second)))
		c.JSON(http.StatusTooManyRequests, gin.H{"error": "too many failed sign-in attempts; try again shortly", "code": "rate_limited"})
		return
	}
	var req struct {
		Password string `json:"password"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || !passwordMatches(req.Password) {
		if err == nil {
			passwordFailures.fail()
		}
		secevent.Record(c, secevent.Event{Type: secevent.SignIn, Outcome: secevent.Failure, Provider: "password", Reason: "wrong_password"})
		c.JSON(http.StatusUnauthorized, gin.H{"error": "wrong password", "code": "wrong_password"})
		return
	}
	passwordFailures.reset()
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
