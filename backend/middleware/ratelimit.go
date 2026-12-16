package middleware

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/time/rate"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
)

// A rate limit bounds how often an account may start an expensive operation
// and must hold across every API instance, so its buckets live in Postgres
// (see db/ratelimit.go). A concurrency cap bounds how much of one process an
// account may occupy at once, so it stays in memory.
//
// Every limiter carries a name, so two routes sharing a caller spend from
// separate buckets.

// localFallbackFactor shrinks the in-process burst used when the shared store
// is unreachable, so several instances falling back together stay near the
// intended total rather than multiplying it.
const localFallbackFactor = 0.5

type visitor struct {
	limiter  *rate.Limiter
	lastSeen time.Time
}

// Limit describes one named budget.
type Limit struct {
	// Name separates this budget from every other one. It becomes part of the
	// bucket key, so it must be stable across restarts and instances.
	Name string
	// RPS is the steady-state refill rate, in requests per second.
	RPS rate.Limit
	// Burst is how much unused budget may accumulate.
	Burst int
	// Cost is how many tokens one request spends. Anything above 1 marks a
	// request as more expensive than a plain API call: an LLM turn, a parser
	// run, an import that will fan out into many upstream fetches.
	Cost float64
}

// RateLimiter returns middleware enforcing limit, keyed by the authenticated
// user and falling back to the client address (see ClientIP) for anonymous
// callers.
func RateLimiter(limit Limit) gin.HandlerFunc {
	if limit.Cost <= 0 {
		limit.Cost = 1
	}
	if limit.Burst <= 0 {
		limit.Burst = 1
	}

	local := newLocalLimiter(limit)

	// Answers and imports both spend AI credits (an import is embedded and
	// read by a model), so both are turned away once they are used up.
	spendsCredits := strings.HasPrefix(limit.Name, "ai.") || strings.HasPrefix(limit.Name, "ingest.")

	return func(c *gin.Context) {
		if spendsCredits && !allowedByAICredits(c) {
			return
		}
		key := limiterKey(c, limit.Name)

		ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
		allowed, err := db.ConsumeRateLimit(ctx, key, float64(limit.Burst), float64(limit.RPS), limit.Cost)
		cancel()

		if err != nil {
			// An outage of the shared store must not remove limiting
			// altogether; fall back to the tighter per-process budget.
			if !errors.Is(err, db.ErrRateLimitUnavailable) {
				logging.Ctx(ctx).Warnf("rate limit store for %q: %v; falling back to in-process limiting", limit.Name, err)
			}
			allowed = local.allow(key, limit.Cost)
		}

		if !allowed {
			c.Header("Retry-After", retryAfterSeconds(limit))
			c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{
				"error": "rate limit exceeded",
				"code":  "rate_limited",
			})
			return
		}
		c.Next()
	}
}

// limiterKey identifies who is being limited, namespaced by limiter name.
func limiterKey(c *gin.Context, name string) string {
	if user := GetUser(c); user != nil {
		return name + "|user:" + user.Email
	}
	return name + "|ip:" + ClientIP(c)
}

func retryAfterSeconds(limit Limit) string {
	if limit.RPS <= 0 {
		return "60"
	}
	secs := int(limit.Cost/float64(limit.RPS)) + 1
	if secs < 1 {
		secs = 1
	}
	if secs > 3600 {
		secs = 3600
	}
	return strconv.Itoa(secs)
}

// localLimiter is the in-process fallback, used only while the shared store
// is unreachable.
type localLimiter struct {
	rps   rate.Limit
	burst int

	mu       sync.Mutex
	visitors map[string]*visitor
}

func newLocalLimiter(limit Limit) *localLimiter {
	burst := int(float64(limit.Burst) * localFallbackFactor)
	if burst < 1 {
		burst = 1
	}
	l := &localLimiter{
		rps:      limit.RPS,
		burst:    burst,
		visitors: make(map[string]*visitor),
	}
	logging.GoForever("middleware.sweep", func() { l.sweep() })
	return l
}

func (l *localLimiter) sweep() {
	for range time.Tick(time.Minute) {
		l.mu.Lock()
		for key, v := range l.visitors {
			if time.Since(v.lastSeen) > 3*time.Minute {
				delete(l.visitors, key)
			}
		}
		l.mu.Unlock()
	}
}

func (l *localLimiter) allow(key string, cost float64) bool {
	l.mu.Lock()
	v, exists := l.visitors[key]
	if !exists {
		v = &visitor{limiter: rate.NewLimiter(l.rps, l.burst)}
		l.visitors[key] = v
	}
	v.lastSeen = time.Now()
	l.mu.Unlock()

	n := int(cost + 0.999)
	if n < 1 {
		n = 1
	}
	if n > l.burst {
		n = l.burst
	}
	return v.limiter.AllowN(time.Now(), n)
}

// ConcurrencyLimiter caps how many requests one caller may have in flight in
// this process at once. Rate limits bound how often work starts, not how much
// is running, and a few concurrent parser or LLM requests can hold far more
// memory than their rate suggests. The cap is per process by design: it
// protects this process's resources.
func ConcurrencyLimiter(name string, max int) gin.HandlerFunc {
	if max < 1 {
		max = 1
	}
	var mu sync.Mutex
	inflight := make(map[string]int)

	return func(c *gin.Context) {
		key := limiterKey(c, name)

		mu.Lock()
		if inflight[key] >= max {
			mu.Unlock()
			c.Header("Retry-After", "5")
			c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{
				"error": "too many concurrent requests; wait for the ones already running to finish",
				"code":  "too_many_concurrent",
			})
			return
		}
		inflight[key]++
		mu.Unlock()

		defer func() {
			mu.Lock()
			if inflight[key] <= 1 {
				delete(inflight, key)
			} else {
				inflight[key]--
			}
			mu.Unlock()
		}()

		c.Next()
	}
}

// allowedByAICredits refuses a route that spends AI credits once the
// account's monthly allowance is used up, with 429 ai_credits_exhausted. It is
// the door check, read from a cache a minute old at most; the allowance itself
// is held before every model call (aiusage.Hold), so a request let in here
// still cannot overrun it. Admins are exempt, and so is any request whose
// allowance cannot be read: a database blip must not read as a used-up
// allowance. Crossing the warning threshold puts one notification a month in
// the person's inbox.
func allowedByAICredits(c *gin.Context) bool {
	user := GetUser(c)
	if user == nil || user.Role == "admin" {
		return true
	}
	b, err := db.GetAICredits(user.Email)
	if err != nil || b.LimitCredits <= 0 {
		return true
	}
	if b.Exhausted {
		writeAICreditsExhausted(c, b.ResetsAt)
		return false
	}
	if b.Warn {
		go func(id string, b db.AICredits) {
			defer logging.Recover(c.Request.Context(), "middleware.allowedByAICredits")
			_ = db.NotifyUserOncePerMonth(id, db.NotifyAICreditsWarning, map[string]any{
				"used_credits": b.UsedCredits, "limit_credits": b.LimitCredits, "resets_at": b.ResetsAt,
			})
		}(user.Email, b)
	}
	return true
}

// AICreditsExhaustedCode is the error code of a request refused because the
// account's monthly AI credits are used up.
const AICreditsExhaustedCode = "ai_credits_exhausted"

// writeAICreditsExhausted aborts with the refusal the UI recognises.
func writeAICreditsExhausted(c *gin.Context, resetsAt string) {
	c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{
		"error":     db.AICreditsExhaustedMessage(),
		"code":      AICreditsExhaustedCode,
		"resets_at": resetsAt,
	})
}
