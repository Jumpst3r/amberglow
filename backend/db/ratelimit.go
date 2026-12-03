package db

import (
	"context"
	"database/sql"
	"errors"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"time"
)

// ErrRateLimitUnavailable is returned when the shared bucket store cannot be
// reached. Callers decide what an unreachable limiter means for them; this
// package does not decide it for them.
var ErrRateLimitUnavailable = errors.New("rate limit store unavailable")

// consumeRateLimitSQL refills a bucket and spends cost tokens from it in one
// statement, so two replicas checking the same bucket at the same moment
// cannot both see it full.
//
// The refill is computed from the row's own updated_at rather than from a
// timer, and is capped at burst. ON CONFLICT DO UPDATE takes a row lock, and
// under READ COMMITTED the second writer re-reads the row the first one wrote,
// so the arithmetic is serialized per bucket. A refused request returns no
// rows: the WHERE clause fails and the UPDATE never runs, which also means a
// refused request does not push the refill clock forward.
const consumeRateLimitSQL = `
INSERT INTO rate_limit_buckets AS b (bucket_key, tokens, updated_at)
VALUES ($1, $2::double precision - $4::double precision, now())
ON CONFLICT (bucket_key) DO UPDATE
   SET tokens = LEAST(
                  $2::double precision,
                  b.tokens + EXTRACT(EPOCH FROM (now() - b.updated_at)) * $3::double precision
                ) - $4::double precision,
       updated_at = now()
 WHERE LEAST(
         $2::double precision,
         b.tokens + EXTRACT(EPOCH FROM (now() - b.updated_at)) * $3::double precision
       ) >= $4::double precision
RETURNING tokens`

// ConsumeRateLimit spends cost tokens from the shared bucket named by key,
// which holds at most burst tokens and refills at refillPerSec.
//
// It reports whether the request is allowed. An error means the store could
// not answer — the caller has not been charged and has not been refused.
func ConsumeRateLimit(ctx context.Context, key string, burst, refillPerSec, cost float64) (bool, error) {
	if DB == nil {
		return false, ErrRateLimitUnavailable
	}
	if cost > burst {
		// A request that can never fit in a full bucket would otherwise be
		// refused forever, which is a configuration mistake, not a limit.
		cost = burst
	}
	var remaining float64
	err := DB.QueryRowContext(ctx, consumeRateLimitSQL, key, burst, refillPerSec, cost).Scan(&remaining)
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, sql.ErrNoRows):
		return false, nil
	default:
		return false, err
	}
}

// PruneRateLimitBuckets drops buckets that have had long enough to refill
// completely, so the table stays proportional to active callers rather than to
// every caller there has ever been. A pruned bucket is indistinguishable from
// a full one, so dropping it changes no decision.
func PruneRateLimitBuckets(ctx context.Context, idleFor time.Duration) (int64, error) {
	if DB == nil {
		return 0, ErrRateLimitUnavailable
	}
	res, err := DB.ExecContext(ctx,
		`DELETE FROM rate_limit_buckets WHERE updated_at < now() - $1::interval`,
		idleFor.String())
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// StartRateLimitBucketSweeper runs the prune on a slow loop. Every replica
// runs it; the deletes are idempotent and cheap, so they need no coordination.
func StartRateLimitBucketSweeper() {
	logging.GoForever("db.StartRateLimitBucketSweeper", func() {
		for range time.Tick(15 * time.Minute) {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			if _, err := PruneRateLimitBuckets(ctx, time.Hour); err != nil &&
				!errors.Is(err, ErrRateLimitUnavailable) {
				logging.Ctx(ctx).Errorf("rate limit bucket sweep: %v", err)
			}
			cancel()
		}
	})
}
