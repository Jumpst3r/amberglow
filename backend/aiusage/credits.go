package aiusage

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Jumpst3r/amberglow/backend/aiprovider"
	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
)

// Monthly AI credits (see db.MicrosPerCredit) are enforced here, at the three
// places a model is called: chat completions, embeddings and reranking. Before
// each call charged to an account with an allowance, the most the call can
// cost is held against the allowance; the call is refused with
// ErrAICreditsExhausted if that does not fit, and the hold is released once
// the call's real usage is in the ledger. So an account's spend never passes
// its allowance, whatever runs on its behalf: answers, imports, background
// discovery, in any process.

// ErrAICreditsExhausted is returned for a model call the charged account's
// monthly AI credits cannot cover.
var ErrAICreditsExhausted = db.ErrAICreditsExhausted

// Exempt reports whether an account is never limited. The API sets it to
// "is an administrator"; nil exempts nobody. A process that cannot tell
// (the worker knows ADMIN_USERS but not sign-in grants) limits by the
// account's allowance alone.
var Exempt func(userID string) bool

// holdTTL is how long a hold counts when its call never releases it (the
// process died mid-call). Longer than any call runs.
const holdTTL = 30 * time.Minute

// MaxOutputTokensEnv bounds how many tokens (reasoning included) a chat
// completion charged to a limited account may produce, so the most it can
// cost is known before it is made.
const MaxOutputTokensEnv = "AI_CREDITS_MAX_OUTPUT_TOKENS"

const defaultMaxOutputTokens = 8192

// MaxOutputTokens is the output bound for limited accounts' completions.
func MaxOutputTokens() int {
	if n, err := strconv.Atoi(strings.TrimSpace(os.Getenv(MaxOutputTokensEnv))); err == nil && n > 0 {
		return n
	}
	return defaultMaxOutputTokens
}

// EstimateTokens bounds the tokens a text of n bytes is likely to make.
// English runs at about four bytes a token and dense scripts at about three,
// so a third errs on the high side, which is the side a hold should err on.
func EstimateTokens(bytes int) int64 {
	return int64(bytes)/3 + 1
}

// limitFor returns the account ctx is charged to and its allowance in cost
// micro-units, ok false when the call is not limited. A lookup that fails
// leaves the call unlimited: a database blip must not stop every answer.
func limitFor(ctx context.Context) (userID string, limitMicros int64, ok bool) {
	a := attributionFrom(ctx)
	if a.Operation == unattributedOperation {
		warnUnattributed(ctx)
	}
	if a.ChargedUserID == "" || a.ChargedUserID == "system" {
		return "", 0, false
	}
	if Exempt != nil && Exempt(a.ChargedUserID) {
		return "", 0, false
	}
	limit, err := db.AICreditLimitMicros(a.ChargedUserID)
	if err != nil {
		logging.Ctx(ctx).Warnf("ai credits: reading the allowance: %v; not limiting this call", err)
		return "", 0, false
	}
	if limit <= 0 {
		return "", 0, false
	}
	return a.ChargedUserID, limit, true
}

// Limited reports whether model calls under ctx are charged to an account
// with a monthly allowance, so a caller knows to bound what it asks for.
func Limited(ctx context.Context) bool {
	_, _, ok := limitFor(ctx)
	return ok
}

// WorstCost is worstCost, for a caller judging whether a call will fit
// before it starts (see Fits).
func WorstCost(deployment string, worst PricedUsage) (int64, bool) {
	return worstCost(deployment, worst)
}

// worstCost prices the most a call can cost: worst's tokens, with its input
// at the dearer of the plain and cache-write rates, since the provider may
// write the prompt to its cache.
func worstCost(deployment string, worst PricedUsage) (int64, bool) {
	plain := worst
	plain.CachedTokens, plain.CacheWriteTokens = 0, 0
	cost, ok := Cost(deployment, plain)
	if !ok {
		return 0, false
	}
	written := plain
	written.CacheWriteTokens = plain.InputTokens
	if c, _ := Cost(deployment, written); c > cost {
		cost = c
	}
	return cost, true
}

var unpricedWarned sync.Map

func noRelease() {}

// Hold sets aside, against the charged account's monthly allowance, the most
// a call to deployment using worst can cost. It returns
// ErrAICreditsExhausted when the allowance cannot cover that, else a release
// to call once the call is over and its usage recorded. The release is never
// nil.
//
// A call that is not limited, a model without rates (nothing to count), and a
// hold that cannot be written (the database is unreachable, so the ledger is
// too) go ahead unheld.
func Hold(ctx context.Context, deployment string, worst PricedUsage) (func(), error) {
	userID, limit, ok := limitFor(ctx)
	if !ok {
		return noRelease, nil
	}
	cost, priced := worstCost(deployment, worst)
	if !priced {
		if _, seen := unpricedWarned.LoadOrStore(deployment, struct{}{}); !seen {
			logging.Ctx(ctx).Warnf("ai credits: %s has no rates, so calls to it do not count against AI credits; set %s", deployment, PricingOverridesEnv)
		}
		return noRelease, nil
	}
	id, err := db.HoldAICost(ctx, userID, limit, cost, holdTTL)
	if errors.Is(err, db.ErrAICreditsExhausted) {
		// Kept as it is: it says how much was left (db.CreditsShortError).
		return noRelease, err
	}
	if err != nil {
		logging.Ctx(ctx).Warnf("ai credits: holding %d micros: %v; not limiting this call", cost, err)
		return noRelease, nil
	}
	return func() {
		if err := db.ReleaseAICost(id); err != nil {
			// The hold lapses on its own at holdTTL.
			logging.Ctx(ctx).Warnf("ai credits: releasing hold %d: %v", id, err)
		}
	}, nil
}

// Reserves: the most one call of a kind can cost, which a request that makes
// one has to find left in the allowance before it starts. Without them a
// request let in with a few credits left runs its cheap steps (planning,
// embedding the question, reranking), spends on them, and is refused only at
// the answer, whose hold is far larger than what is left.
const (
	// answerReservePromptTokens is the prompt an answer is reserved for:
	// the passages, instructions and earlier turns of a typical question.
	// A larger prompt (papers read whole, a long paper chat) holds more when
	// it is made, and is refused then if that does not fit.
	answerReservePromptTokens = 16_000
	// lightReservePromptTokens is the prompt of a small task (a summary
	// title, a suggestion) on the light model.
	lightReservePromptTokens = 4_000
)

func init() {
	// The meter, the admin console and the door all judge "used up" by
	// whether an answer still fits.
	db.AICreditReserveMicros = AnswerReserveMicros
}

// AnswerReserveMicros is the most an answer on the answer model can cost
// (see answerReservePromptTokens), in cost micro-units; 0 when the model is
// not configured or has no rates.
func AnswerReserveMicros() int64 {
	return reserveFor(func(c *aiprovider.Config) string { return c.HeavyModel }, answerReservePromptTokens)
}

// LightReserveMicros is the most a small task on the light model can cost.
func LightReserveMicros() int64 {
	return reserveFor(func(c *aiprovider.Config) string { return c.LightModel }, lightReservePromptTokens)
}

func reserveFor(model func(*aiprovider.Config) string, promptTokens int64) int64 {
	c, err := aiprovider.Load()
	if err != nil || c == nil || model(c) == "" {
		return 0
	}
	cost, ok := worstCost(model(c), PricedUsage{InputTokens: promptTokens, OutputTokens: int64(MaxOutputTokens())})
	if !ok {
		return 0
	}
	return cost
}

// Fits reports whether userID's allowance, read fresh with the holds in
// force, still has reserveMicros left, and how much it has left. An account
// without a limit, an exempt one and a failed read all fit: a database blip
// must not read as a used-up allowance.
func Fits(ctx context.Context, userID string, reserveMicros int64) (ok bool, leftMicros int64) {
	if userID == "" || userID == "system" || (Exempt != nil && Exempt(userID)) {
		return true, 0
	}
	limit, err := db.AICreditLimitMicros(userID)
	if err != nil || limit <= 0 {
		return true, 0
	}
	committed, err := db.AICreditsCommittedMicros(ctx, userID)
	if err != nil {
		logging.Ctx(ctx).Warnf("ai credits: reading what is spent: %v; letting this through", err)
		return true, 0
	}
	left := max(limit-committed, 0)
	return committed+reserveMicros <= limit && committed < limit, left
}

var unattributedWarned sync.Map

// warnUnattributed logs, once per call site, a model call made with no
// attribution: it is charged to nobody and no allowance bounds it, which is
// right only for the operator's own background work, and that should say so
// with WithAttribution(ctx, "system", ...). The call site is the first frame
// outside the packages that wrap model calls.
func warnUnattributed(ctx context.Context) {
	pcs := make([]uintptr, 32)
	n := runtime.Callers(2, pcs)
	frames := runtime.CallersFrames(pcs[:n])
	site := "unknown"
	for {
		f, more := frames.Next()
		if !strings.Contains(f.Function, "/backend/aiusage.") && !strings.Contains(f.Function, "/backend/llm.") &&
			!strings.Contains(f.Function, "/backend/rerank.") && !strings.Contains(f.Function, "/backend/aiprovider.") {
			site = fmt.Sprintf("%s (%s:%d)", f.Function, f.File, f.Line)
			break
		}
		if !more {
			break
		}
	}
	if _, seen := unattributedWarned.LoadOrStore(site, struct{}{}); !seen {
		logging.Ctx(ctx).Warnf("ai credits: model call from %s has no attribution, so no account is charged and no allowance bounds it", site)
	}
}
