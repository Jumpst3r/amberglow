package db

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// AI credits measure model use by what it costs, so a cheap embedding token
// and an expensive answer token draw on the allowance in proportion. One
// credit is a thousandth of the AI cost currency (AI_COST_CURRENCY): the
// ledger's cost micro-units divided by MicrosPerCredit.
//
// Allowance environment, in credits per calendar month (UTC):
//
//   - USER_MONTHLY_AI_CREDITS is the default for an account without an
//     override of its own. Unset or 0 means no limit.
//   - SIGNUP_AI_CREDITS and INVITE_SIGNUP_AI_CREDITS are written onto an
//     account as its override when it is created (or let in from the queue):
//     the first for one that arrived without an invite, the second for one
//     that came through an invite link or an administrator's share link.
//     Unset leaves the account on the default. Accounts that already exist
//     keep what they have.
//
// A per-account override (users.monthly_ai_credits) wins either way, with 0
// meaning no limit.
const (
	MonthlyAICreditsEnv      = "USER_MONTHLY_AI_CREDITS"
	SignupAICreditsEnv       = "SIGNUP_AI_CREDITS"
	InviteSignupAICreditsEnv = "INVITE_SIGNUP_AI_CREDITS"

	// MonthlyTokenLimitEnv is the token budget AI credits replaced. It is
	// no longer enforced; WarnRetiredLimitSettings says so at startup.
	MonthlyTokenLimitEnv = "USER_MONTHLY_TOKEN_LIMIT"
)

// MicrosPerCredit is how many cost micro-units make one credit.
const MicrosPerCredit = 1000

// AICreditWarnFraction is the share of an allowance at which the account is
// warned.
const AICreditWarnFraction = 0.8

// ErrAICreditsExhausted is returned for a model call the account's monthly AI
// credits cannot cover.
var ErrAICreditsExhausted = errors.New("monthly AI credits used up")

// ErrAICreditsUnavailable is returned for a model call charged to an account
// whose allowance could not be read (the database did not answer). The call
// is refused rather than let through unlimited: a check that fails open is
// one an outage, or anyone who can provoke one, spends past. It is
// temporary, so routes answer 503 and the reader is asked to try again.
var ErrAICreditsUnavailable = errors.New("AI credits could not be checked")

// AICreditsUnavailableMessage is the reader's sentence for a call refused
// with ErrAICreditsUnavailable.
const AICreditsUnavailableMessage = "Your AI credits could not be checked just now. Please try again in a minute."

// CreditsShortError is a refusal for want of AI credits that says how much
// of the allowance was left, so the reader can be told "too few left for
// this" rather than "used up" when a large call does not fit. It matches
// ErrAICreditsExhausted under errors.Is.
type CreditsShortError struct {
	// LeftMicros is what the allowance had left, holds in force counted.
	LeftMicros int64
}

func (e *CreditsShortError) Error() string { return ErrAICreditsExhausted.Error() }

func (e *CreditsShortError) Is(target error) bool { return target == ErrAICreditsExhausted }

// AICreditReserveMicros is the most one answer can cost, in cost
// micro-units: an allowance with less than this left cannot start one, so
// it reads as used up. The aiusage package sets it from the answer model's
// rates; nil (or 0) reserves nothing.
var AICreditReserveMicros func() int64

func aiCreditReserve() int64 {
	if AICreditReserveMicros == nil {
		return 0
	}
	return max(AICreditReserveMicros(), 0)
}

func creditsEnv(name string) int64 {
	n, err := strconv.ParseInt(strings.TrimSpace(os.Getenv(name)), 10, 64)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// DefaultMonthlyAICredits is the deployment default, 0 for no limit.
func DefaultMonthlyAICredits() int64 { return creditsEnv(MonthlyAICreditsEnv) }

// SignupAICredits is the allowance written onto an account that arrives
// through source (see SetSignupSource), or nil to leave it on the default.
// Administrators get none: they are never limited.
func SignupAICredits(source string) *int64 {
	name := SignupAICreditsEnv
	switch source {
	case "admin":
		return nil
	case "invite", "share":
		name = InviteSignupAICreditsEnv
	}
	if strings.TrimSpace(os.Getenv(name)) == "" {
		return nil
	}
	n := creditsEnv(name)
	return &n
}

// WarnRetiredLimitSettings returns a warning for each limit setting that is
// set but no longer read, for the caller to log once at startup.
func WarnRetiredLimitSettings() []string {
	if strings.TrimSpace(os.Getenv(MonthlyTokenLimitEnv)) == "" {
		return nil
	}
	return []string{MonthlyTokenLimitEnv + " is no longer enforced: AI use is limited in credits now. Set " +
		MonthlyAICreditsEnv + " (credits per month; one credit is a thousandth of the AI cost currency) instead."}
}

type limitsEntry struct {
	storage *int64
	credits *int64
	// spent is this month's recorded AI cost, in micro-units.
	spent   int64
	expires time.Time
}

// limitsTTL bounds how stale an override or a month's usage may be when they
// are shown or checked at the door of a request. A minute of slack is
// immaterial there; the hold taken before each model call (HoldAICost) reads
// the ledger fresh, so the allowance itself is never overrun.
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

// monthStartSQL is the first instant of the current calendar month in UTC,
// whatever the session's time zone: the month an allowance covers.
const monthStartSQL = `(date_trunc('month', NOW() AT TIME ZONE 'UTC') AT TIME ZONE 'UTC')`

// carriedSpendSQL is what users row u carried over this month from a deleted
// account of the same person (see deleted_account_marks.go).
const carriedSpendSQL = `(CASE WHEN u.carried_ai_spend_month = ` + monthStartSQL + `
	THEN u.carried_ai_spend_micros ELSE 0 END)`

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
		SELECT u.storage_limit_bytes, u.monthly_ai_credits,
			COALESCE((SELECT SUM(estimated_cost_micros) FROM ai_usage_events
				WHERE charged_user_id = u.user_id AND created_at >= `+monthStartSQL+`), 0)
			+ `+carriedSpendSQL+`
		FROM users u WHERE u.user_id = $1
	`, userID).Scan(&e.storage, &e.credits, &e.spent)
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

func (e limitsEntry) creditLimit() int64 {
	if e.credits != nil {
		return *e.credits
	}
	return DefaultMonthlyAICredits()
}

// AICreditLimitMicros is the account's monthly allowance in cost micro-units,
// 0 for no limit (cached for limitsTTL).
func AICreditLimitMicros(userID string) (int64, error) {
	e, err := loadUserLimits(userID)
	if err != nil {
		return 0, err
	}
	return e.creditLimit() * MicrosPerCredit, nil
}

// AICredits is one account's AI use this calendar month against its monthly
// allowance, in credits. LimitCredits 0 means no limit.
//
// Exhausted means the allowance can no longer cover an answer: what is left
// is below ReserveCredits, the most one answer can cost, which is what the
// hold before the answer's model call asks for. Spend stops short of the
// limit by up to that much (a hold never lets it pass), so "used up" has to
// be judged the same way or the meter would show credits that no question
// can use. Smaller calls (imports, summaries) may still fit.
type AICredits struct {
	UsedCredits  int64 `json:"used_credits"`
	LimitCredits int64 `json:"limit_credits"`
	// ReserveCredits is the most one answer can cost.
	ReserveCredits int64   `json:"reserve_credits"`
	Fraction       float64 `json:"fraction"`
	Warn           bool    `json:"warn"`
	Exhausted      bool    `json:"exhausted"`
	ResetsAt       string  `json:"resets_at"`
}

// AICreditsResetAt is when every allowance renews: the start of next month,
// UTC, as RFC 3339.
func AICreditsResetAt() string {
	now := time.Now().UTC()
	return time.Date(now.Year(), now.Month()+1, 1, 0, 0, 0, 0, time.UTC).Format(time.RFC3339)
}

// AICreditsRenewalDay is the day allowances renew, as "1 January".
func AICreditsRenewalDay() string {
	t, _ := time.Parse(time.RFC3339, AICreditsResetAt())
	return t.Format("2 January")
}

// AICreditsExhaustedMessage is what a refusal says to the reader, as a
// sentence any screen can show as it is.
func AICreditsExhaustedMessage() string {
	return "You have used this month's AI credits. They renew on " + AICreditsRenewalDay() + "."
}

// AICreditsShortMessage is a refusal's sentence when some credits are left,
// just too few for what was asked.
func AICreditsShortMessage(leftCredits int64) string {
	if leftCredits <= 0 {
		return AICreditsExhaustedMessage()
	}
	unit := "credits"
	if leftCredits == 1 {
		unit = "credit"
	}
	return "You have too few AI credits left for this (" + strconv.FormatInt(leftCredits, 10) + " " + unit +
		"). They renew on " + AICreditsRenewalDay() + "."
}

// AICreditsRefusalMessage is the sentence for a call refused with err (an
// ErrAICreditsExhausted): "used up", or "too few left" when the refusal
// says some were.
func AICreditsRefusalMessage(err error) string {
	var short *CreditsShortError
	if errors.As(err, &short) {
		return AICreditsShortMessage(short.LeftMicros / MicrosPerCredit)
	}
	return AICreditsExhaustedMessage()
}

// GetAICreditsNow is GetAICredits read fresh, for a meter that has just
// watched credits being spent.
func GetAICreditsNow(userID string) (AICredits, error) {
	forgetUserLimits(userID)
	return GetAICredits(userID)
}

// GetAICredits reads the account's allowance (cached for limitsTTL).
func GetAICredits(userID string) (AICredits, error) {
	e, err := loadUserLimits(userID)
	if err != nil {
		return AICredits{}, err
	}
	return creditsFrom(e.creditLimit(), e.spent, aiCreditReserve()), nil
}

// creditsFrom reports an allowance of limit credits with spentMicros used
// and reserveMicros the most an answer can cost.
func creditsFrom(limit, spentMicros, reserveMicros int64) AICredits {
	b := AICredits{
		// Rounded up: a sliver of use is not "0 used", and a used-up
		// allowance must never read as having one credit left.
		UsedCredits:  (spentMicros + MicrosPerCredit - 1) / MicrosPerCredit,
		LimitCredits: limit,
		ResetsAt:     AICreditsResetAt(),
	}
	if limit > 0 {
		limitMicros := limit * MicrosPerCredit
		b.ReserveCredits = (reserveMicros + MicrosPerCredit - 1) / MicrosPerCredit
		b.Fraction = float64(spentMicros) / float64(limitMicros)
		// Warned once what is left, less one answer, is a fifth of the
		// allowance or less: the share answers can still use, not the bar.
		b.Warn = float64(spentMicros+reserveMicros) >= AICreditWarnFraction*float64(limitMicros)
		b.Exhausted = spentMicros+reserveMicros > limitMicros || spentMicros >= limitMicros
	}
	return b
}

// AICreditsCommittedMicros is what the account has spent this month plus
// every hold still in force, read fresh: what a call starting now has to
// fit beside.
func AICreditsCommittedMicros(ctx context.Context, userID string) (int64, error) {
	if DB == nil {
		return 0, errors.New("database not connected")
	}
	var committed int64
	err := DB.QueryRowContext(ctx, committedSQL, userID).Scan(&committed)
	return committed, err
}

// committedSQL sums this month's recorded cost and the holds in force for $1.
const committedSQL = `
		SELECT COALESCE((SELECT SUM(estimated_cost_micros) FROM ai_usage_events
				WHERE charged_user_id = $1 AND created_at >= ` + monthStartSQL + `), 0)
			+ COALESCE((SELECT ` + carriedSpendSQL + ` FROM users u WHERE u.user_id = $1), 0)
			+ COALESCE((SELECT SUM(cost_micros) FROM ai_credit_holds
				WHERE user_id = $1 AND expires_at > NOW()), 0)`

// aiCreditHoldsSweep bounds how many expired holds one HoldAICost deletes.
const aiCreditHoldsSweep = 100

// HoldAICost sets aside costMicros of userID's monthly allowance of
// limitMicros for a model call about to be made, returning the hold's id for
// ReleaseAICost. It returns ErrAICreditsExhausted when this month's recorded
// cost, plus every hold still in force, plus costMicros would pass the limit.
//
// Holds for one account are taken one at a time (a transaction-scoped
// advisory lock), and each counts until it is released or ttl passes, so
// calls running at once — in any process — cannot together spend more than
// the allowance.
func HoldAICost(ctx context.Context, userID string, limitMicros, costMicros int64, ttl time.Duration) (int64, error) {
	if DB == nil {
		return 0, errors.New("database not connected")
	}
	tx, err := DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback() //nolint:errcheck // a no-op once committed
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext('ai_credits:' || $1))`, userID); err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM ai_credit_holds WHERE id IN (
			SELECT id FROM ai_credit_holds WHERE user_id = $1 AND expires_at <= NOW() LIMIT $2)
	`, userID, aiCreditHoldsSweep); err != nil {
		return 0, err
	}
	var committed int64
	if err := tx.QueryRowContext(ctx, committedSQL, userID).Scan(&committed); err != nil {
		return 0, err
	}
	if committed+costMicros > limitMicros {
		return 0, &CreditsShortError{LeftMicros: max(limitMicros-committed, 0)}
	}
	var id int64
	if err := tx.QueryRowContext(ctx, `
		INSERT INTO ai_credit_holds (user_id, cost_micros, expires_at)
		VALUES ($1, $2, NOW() + make_interval(secs => $3)) RETURNING id
	`, userID, costMicros, ttl.Seconds()).Scan(&id); err != nil {
		return 0, err
	}
	return id, tx.Commit()
}

// ReleaseAICost ends a hold once its call is over (and its usage, if any, is
// in the ledger).
func ReleaseAICost(id int64) error {
	if DB == nil {
		return errors.New("database not connected")
	}
	_, err := DB.Exec(`DELETE FROM ai_credit_holds WHERE id = $1`, id)
	return err
}
