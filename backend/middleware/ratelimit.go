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

// Rate limiting has two jobs here and they are not the same job. A rate limit
// bounds how often an account may start an expensive operation, and it has to
// hold across every replica or it is not the limit it claims to be — those
// buckets live in Postgres (see db/ratelimit.go). A concurrency cap bounds how
// much of one replica an account may occupy at once, and that is a property of
// the process, so it stays in memory.
//
// Every limiter carries a name. Without one, two routes sharing a caller would
// spend from the same bucket, and a cheap route would be refused because an
// expensive one had been busy.

// localFallbackFactor shrinks the in-process burst used when the shared store
// is unreachable. Each replica then allows at most this fraction of the stated
// burst, so N replicas falling back together stay near the intended total
// rather than multiplying it.
const localFallbackFactor = 0.5

type visitor struct {
	limiter  *rate.Limiter
	lastSeen time.Time
}

// Limit describes one named budget.
type Limit struct {
	// Name separates this budget from every other one. It becomes part of the
	// bucket key, so it must be stable across restarts and replicas.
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

	spendsTokens := strings.HasPrefix(limit.Name, "ai.")

	return func(c *gin.Context) {
		if spendsTokens && !allowedByTokenBudget(c) {
			return
		}
		key := limiterKey(c, limit.Name)

		ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
		allowed, err := db.ConsumeRateLimit(ctx, key, float64(limit.Burst), float64(limit.RPS), limit.Cost)
		cancel()

		if err != nil {
			// The shared store is the limit of record, but an outage must not
			// remove limiting altogether — that is exactly when a caller is
			// most likely to be hammering something. Fall back to the tighter
			// per-process budget.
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

// localLimiter is the in-process fallback: the old behaviour, deliberately
// tightened, used only while the shared store is unreachable.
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

// ConcurrencyLimiter caps how many requests one caller may have in flight on
// this replica at once. Rate limits bound how often work starts; they do not
// bound how much work is running, and a handful of concurrent parser or
// LLM requests can hold far more memory than their request rate suggests.
//
// The cap is per replica by design: it protects this process's resources, and
// what it is protecting is not shared with the other replicas.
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

// allowedByTokenBudget applies the account's monthly AI token budget to a
// route that spends tokens, aborting with 429 token_budget_exceeded when it is
// used up. Admins are exempt, and so is any request whose budget cannot be
// read: a database blip must not read as an exhausted budget. Crossing the
// warning threshold puts one notification a month in the person's inbox.
func allowedByTokenBudget(c *gin.Context) bool {
	user := GetUser(c)
	if user == nil || user.Role == "admin" {
		return true
	}
	b, err := db.GetTokenBudget(user.Email)
	if err != nil || b.LimitTokens <= 0 {
		return true
	}
	if b.Exceeded {
		c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{
			"error":     "monthly AI budget used up",
			"code":      "token_budget_exceeded",
			"budget":    b,
			"resets_at": b.ResetsAt,
		})
		return false
	}
	if b.Warn {
		go func(id string, b db.TokenBudget) {
			defer logging.Recover(c.Request.Context(), "middleware.allowedByTokenBudget")
			_ = db.NotifyUserOncePerMonth(id, db.NotifyTokenBudgetWarning, map[string]any{
				"used_tokens": b.UsedTokens, "limit_tokens": b.LimitTokens, "resets_at": b.ResetsAt,
			})
		}(user.Email, b)
	}
	return true
}
