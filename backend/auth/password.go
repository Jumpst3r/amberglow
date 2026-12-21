package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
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
// long lock would let anyone keep them out. Browsers the owner has signed in
// from before carry a device cookie and spend from a budget of their own
// (knownDeviceFailures), so strangers' guesses do not lock them out.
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
	// pending counts attempts admitted by begin whose password is still
	// being compared.
	pending int
	last    time.Time
	until   time.Time
	now     func() time.Time
}

var (
	passwordFailures    = &loginBackoff{now: time.Now}
	knownDeviceFailures = &loginBackoff{now: time.Now}
)

// passwordBusyWait is the Retry-After of an attempt refused because another
// one is being checked.
const passwordBusyWait = time.Second

// begin admits one attempt, or says how long to wait. Admission and the
// failures it may still add are counted in one step: once the free failures
// are spent, only one attempt is checked at a time, so a burst cannot have
// many guesses compared before the first of them shuts the sign-in. An
// admitted attempt must be closed with end.
func (b *loginBackoff) begin() time.Duration {
	b.mu.Lock()
	defer b.mu.Unlock()
	if d := b.until.Sub(b.now()); d > 0 {
		return d
	}
	if b.pending > 0 && b.failures+b.pending >= passwordFreeFailures {
		return passwordBusyWait
	}
	b.pending++
	return 0
}

// end closes an attempt begin admitted: ok resets the budget, a wrong password
// counts as a failure.
func (b *loginBackoff) end(ok bool) {
	b.mu.Lock()
	b.pending--
	b.mu.Unlock()
	if ok {
		b.reset()
	} else {
		b.fail()
	}
}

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

// passwordDeviceCookie marks a browser the owner has signed in from with the
// password. It holds a random id and its HMAC under JWT_SECRET, keyed to the
// password too, so changing either forgets every device. It grants nothing
// but a failure budget apart from strangers'.
const (
	passwordDeviceCookie = "pw_device"
	passwordDeviceTTL    = 400 * 24 * time.Hour
)

func passwordDeviceMAC(id []byte) []byte {
	secret := os.Getenv("JWT_SECRET")
	if secret == "" || passwordDigest == nil {
		return nil
	}
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte("amberglow password device\x00"))
	m.Write(passwordDigest)
	m.Write(id)
	return m.Sum(nil)
}

// knownPasswordDevice reports whether the request carries a device cookie
// this install issued for the current password.
func knownPasswordDevice(c *gin.Context) bool {
	v, err := c.Cookie(passwordDeviceCookie)
	if err != nil {
		return false
	}
	idPart, macPart, ok := strings.Cut(v, ".")
	if !ok {
		return false
	}
	id, err1 := base64.RawURLEncoding.DecodeString(idPart)
	mac, err2 := base64.RawURLEncoding.DecodeString(macPart)
	want := passwordDeviceMAC(id)
	return err1 == nil && err2 == nil && len(id) == 16 && want != nil && hmac.Equal(mac, want)
}

// rememberPasswordDevice sets a device cookie after a successful sign-in.
func rememberPasswordDevice(c *gin.Context) {
	id := make([]byte, 16)
	if _, err := rand.Read(id); err != nil {
		return
	}
	mac := passwordDeviceMAC(id)
	if mac == nil {
		return
	}
	v := base64.RawURLEncoding.EncodeToString(id) + "." + base64.RawURLEncoding.EncodeToString(mac)
	setStrictCookie(c, passwordDeviceCookie, v, int(passwordDeviceTTL/time.Second), http.SameSiteStrictMode)
}

// passwordLoginHandler signs the single user in. The rate limit in front of
// it (middleware.PasswordLoginLimit) is keyed by client address; the shared
// failed-attempt budget (passwordFailures) covers every address at once.
func passwordLoginHandler(c *gin.Context) {
	if HasProviders() {
		c.JSON(http.StatusNotFound, gin.H{"error": "password sign-in is not enabled"})
		return
	}
	var req struct {
		Password string `json:"password"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		secevent.Record(c, secevent.Event{Type: secevent.SignIn, Outcome: secevent.Failure, Provider: "password", Reason: "wrong_password"})
		c.JSON(http.StatusUnauthorized, gin.H{"error": "wrong password", "code": "wrong_password"})
		return
	}
	// While the sign-in is shut no attempt is checked, right or wrong. The
	// gate is taken only once the body is read, so a slow body cannot hold an
	// admitted attempt open.
	budget := passwordFailures
	if knownPasswordDevice(c) {
		budget = knownDeviceFailures
	}
	if d := budget.begin(); d > 0 {
		c.Header("Retry-After", strconv.Itoa(int((d+time.Second-1)/time.Second)))
		c.JSON(http.StatusTooManyRequests, gin.H{"error": "too many failed sign-in attempts; try again shortly", "code": "rate_limited"})
		return
	}
	ok := passwordMatches(req.Password)
	budget.end(ok)
	if !ok {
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
	// An owner with no row at startup had no fingerprint stored: keep the
	// current password's now, so a later change is noticed.
	if currentPasswordFingerprint != "" {
		if err := db.SetPasswordFingerprint(OwnerID, currentPasswordFingerprint, true); err != nil {
			logging.Ctx(c.Request.Context()).Errorf("auth: storing the password fingerprint: %v", err)
		}
	}
	const name = "Owner"
	if err := db.RecordSignIn(OwnerID, db.SignInProfile{DisplayName: name}, status == db.UserStatusApproved); err != nil {
		// Activity tracking is informational; never deny a login over it.
		logging.Ctx(c.Request.Context()).Errorf("auth: recording sign-in: %v", err)
	}
	if !issueSession(c, OwnerID, name, "", status) {
		return
	}
	rememberPasswordDevice(c)
	secevent.Record(c, secevent.Event{Type: secevent.SignIn, Subject: OwnerID, Provider: "password"})
	c.JSON(http.StatusOK, gin.H{"status": status})
}

// passwordRoutes adds the password sign-in endpoint.
func passwordRoutes(r *gin.RouterGroup) {
	r.POST("/auth/password", middleware.RateLimiter(middleware.PasswordLoginLimit()), passwordLoginHandler)
}
