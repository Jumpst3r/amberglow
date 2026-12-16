package aiusage

import (
	"context"
	"errors"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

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
		return noRelease, ErrAICreditsExhausted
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
