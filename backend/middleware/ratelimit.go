package middleware

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/time/rate"

	"github.com/Jumpst3r/amberglow/backend/aiusage"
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
	// Credits is what the route needs left of the account's monthly AI
	// credits to be let in at all (see CreditsGate).
	Credits CreditsGate
}

// CreditsGate says what a route needs left of the account's AI credits
// before it starts. The allowance itself is enforced before every model call
// (aiusage.Hold); the gate turns a request away at the door, with
// ai_credits_exhausted, when its main model call could not be made anyway,
// rather than let it spend on its cheaper steps and fail at the end.
type CreditsGate int

const (
	// CreditsNone lets the route in whatever is left: it has a use without
	// the model (an upload is stored and indexed later, a feed is ordered
	// without it) and copes with a refused call itself.
	CreditsNone CreditsGate = iota
	// CreditsAnswer needs room for one answer on the answer model
	// (aiusage.AnswerReserveMicros): questions, paper chat, the assistant.
	CreditsAnswer
	// CreditsLight needs room for one small task on the light model.
	CreditsLight
)

// WithoutCreditsGate is limit with no AI credits gate, for a route that
// serves what is already made (a stored summary) and only calls the model
// when it has to.
func (l Limit) WithoutCreditsGate() Limit {
	l.Credits = CreditsNone
	return l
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

	return func(c *gin.Context) {
		if limit.Credits != CreditsNone && !allowedByAICredits(c, limit.Credits) {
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
				"error": "Too many requests in a short time. Wait a little and try again.",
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
				"error": "Too much is running at once. Wait for it to finish and try again.",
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

// allowedByAICredits refuses a route that needs AI credits (see CreditsGate)
// when the account's allowance, read fresh with the holds of calls in flight,
// cannot cover the route's main model call, with 429 ai_credits_exhausted.
// This is the same test the hold before that call makes, so a request let in
// here gets its answer and one turned away would not have. Admins are exempt.
// An allowance that cannot be read is refused with 503
// ai_credits_unavailable, not let through (the hold would refuse the call
// anyway) and not reported as used up. Crossing the warning threshold puts one
// notification a month in the person's inbox.
func allowedByAICredits(c *gin.Context, gate CreditsGate) bool {
	user := GetUser(c)
	if user == nil || user.Role == "admin" {
		return true
	}
	reserve := aiusage.AnswerReserveMicros()
	if gate == CreditsLight {
		reserve = aiusage.LightReserveMicros()
	}
	ok, left, err := aiusage.Fits(c.Request.Context(), user.Email, reserve)
	if err != nil {
		c.AbortWithStatusJSON(http.StatusServiceUnavailable, AICreditsUnavailableBody())
		return false
	}
	if !ok {
		writeAICreditsRefusal(c, left)
		return false
	}
	if b, err := db.GetAICredits(user.Email); err == nil && b.LimitCredits > 0 && b.Warn {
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
// account's monthly AI credits cannot cover it.
const AICreditsExhaustedCode = "ai_credits_exhausted"

// AICreditsUnavailableCode is the error code of a request refused because
// the account's AI credits could not be read (aiusage.ErrAICreditsUnavailable).
// Temporary: the route answers 503 and the reader may try again.
const AICreditsUnavailableCode = "ai_credits_unavailable"

// AICreditsUnavailableBody is the JSON of a refusal for want of a readable
// allowance. Streams send it as their error event.
func AICreditsUnavailableBody() gin.H {
	return gin.H{
		"error":   db.AICreditsUnavailableMessage,
		"message": db.AICreditsUnavailableMessage,
		"code":    AICreditsUnavailableCode,
	}
}

// writeAICreditsRefusal aborts with the refusal the UI recognises, saying
// "used up" or "too few left" by what leftMicros the allowance had.
func writeAICreditsRefusal(c *gin.Context, leftMicros int64) {
	c.AbortWithStatusJSON(http.StatusTooManyRequests, AICreditsRefusalBody(&db.CreditsShortError{LeftMicros: leftMicros}))
}

// AICreditsRefusalBody is the JSON of a refusal for want of AI credits, for
// err an ErrAICreditsExhausted: the reader's sentence, the code the UI
// recognises and when the credits renew. Streams send it as their error
// event.
func AICreditsRefusalBody(err error) gin.H {
	return gin.H{
		"error":     db.AICreditsRefusalMessage(err),
		"message":   db.AICreditsRefusalMessage(err),
		"code":      AICreditsExhaustedCode,
		"resets_at": db.AICreditsResetAt(),
	}
}
