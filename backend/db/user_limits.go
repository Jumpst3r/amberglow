package db

import (
	"database/sql"
	"errors"
	"os"
	"strconv"
	"sync"
	"time"
)

// MonthlyTokenLimitEnv sets the deployment-wide monthly AI token budget per
// account. Unset or 0 means unlimited; a per-account override
// (users.monthly_token_limit) wins either way, with 0 meaning unlimited.
const MonthlyTokenLimitEnv = "USER_MONTHLY_TOKEN_LIMIT"

// TokenWarnFraction is the share of a budget at which the account is warned.
const TokenWarnFraction = 0.8

// DefaultMonthlyTokenLimit is the deployment default, 0 for unlimited.
func DefaultMonthlyTokenLimit() int64 {
	n, err := strconv.ParseInt(os.Getenv(MonthlyTokenLimitEnv), 10, 64)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

type limitsEntry struct {
	storage *int64
	tokens  *int64
	used    int64
	expires time.Time
}

// limitsTTL bounds how stale an override or a month's usage may be when a
// budget is checked. A minute of slack on a monthly budget is immaterial and
// keeps the check off the database for a burst of requests.
const limitsTTL = time.Minute

var (
	limitsMu    sync.Mutex
	limitsCache = map[string]limitsEntry{}
)

func forgetUserLimits(userID string) {
	limitsMu.Lock()
	delete(limitsCache, userID)
	limitsMu.Unlock()
}

func loadUserLimits(userID string) (limitsEntry, error) {
	if DB == nil {
		return limitsEntry{}, errors.New("database not connected")
	}
	now := time.Now()
	limitsMu.Lock()
	if e, ok := limitsCache[userID]; ok && now.Before(e.expires) {
		limitsMu.Unlock()
		return e, nil
	}
	limitsMu.Unlock()

	var e limitsEntry
	err := DB.QueryRow(`
		SELECT u.storage_limit_bytes, u.monthly_token_limit,
			COALESCE((SELECT SUM(total_tokens) FROM ai_usage_events
				WHERE charged_user_id = u.user_id AND created_at >= date_trunc('month', NOW())), 0)
		FROM users u WHERE u.user_id = $1
	`, userID).Scan(&e.storage, &e.tokens, &e.used)
	if err == sql.ErrNoRows {
		err = nil // no row: defaults, no usage
	}
	if err != nil {
		return e, err
	}
	e.expires = now.Add(limitsTTL)
	limitsMu.Lock()
	if len(limitsCache) >= 10_000 {
		limitsCache = map[string]limitsEntry{}
	}
	limitsCache[userID] = e
	limitsMu.Unlock()
	return e, nil
}

// StorageLimitBytesFor is the storage limit for one account: its override if
// set, else the deployment default (none for the single user, see
// defaultStorageLimitFor). A failed lookup falls back to the default. 0 means
// no limit.
func StorageLimitBytesFor(userID string) int64 {
	if e, err := loadUserLimits(userID); err == nil && e.storage != nil && *e.storage > 0 {
		return *e.storage
	}
	return defaultStorageLimitFor(userID)
}

// TokenBudget is one account's AI token use this calendar month against its
// budget. Limit 0 means unlimited.
type TokenBudget struct {
	UsedTokens  int64   `json:"used_tokens"`
	LimitTokens int64   `json:"limit_tokens"`
	Fraction    float64 `json:"fraction"`
	Warn        bool    `json:"warn"`
	Exceeded    bool    `json:"exceeded"`
	ResetsAt    string  `json:"resets_at"`
}

// GetTokenBudget reads the account's budget (cached for limitsTTL).
func GetTokenBudget(userID string) (TokenBudget, error) {
	e, err := loadUserLimits(userID)
	if err != nil {
		return TokenBudget{}, err
	}
	limit := DefaultMonthlyTokenLimit()
	if e.tokens != nil {
		limit = *e.tokens
	}
	now := time.Now().UTC()
	b := TokenBudget{
		UsedTokens:  e.used,
		LimitTokens: limit,
		ResetsAt:    time.Date(now.Year(), now.Month()+1, 1, 0, 0, 0, 0, time.UTC).Format(time.RFC3339),
	}
	if limit > 0 {
		b.Fraction = float64(e.used) / float64(limit)
		b.Warn = b.Fraction >= TokenWarnFraction
		b.Exceeded = e.used >= limit
	}
	return b, nil
}
