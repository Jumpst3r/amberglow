package db

import (
	"database/sql"
	"encoding/json"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"time"

	"github.com/lib/pq"
)

// GetTourDismissed returns true if the user has permanently dismissed the welcome tour.
func GetTourDismissed(userEmail string) (bool, error) {
	var dismissed bool
	err := DB.QueryRow(
		`SELECT welcome_tour_dismissed FROM user_preferences WHERE user_id = $1`,
		userEmail,
	).Scan(&dismissed)
	if err == sql.ErrNoRows {
		// Row not found means the preference has never been set; treat as false.
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return dismissed, nil
}

// SetTourDismissed persistently marks the welcome tour as dismissed for the given user.
func SetTourDismissed(userEmail string) error {
	_, err := DB.Exec(`
		INSERT INTO user_preferences (user_id, welcome_tour_dismissed)
		VALUES ($1, TRUE)
		ON CONFLICT (user_id) DO UPDATE SET welcome_tour_dismissed = TRUE
	`, userEmail)
	return err
}

// GetCollapsedCollections returns the collection paths the user has folded up
// in the library's collection tree.
func GetCollapsedCollections(userEmail string) ([]string, error) {
	var collapsed pq.StringArray
	err := DB.QueryRow(
		`SELECT collapsed_collections FROM user_preferences WHERE user_id = $1`, userEmail,
	).Scan(&collapsed)
	if err == sql.ErrNoRows {
		return []string{}, nil
	}
	if err != nil {
		return nil, err
	}
	return collapsed, nil
}

// SetCollapsedCollections records which collections the user has folded up.
// The client sends the whole set rather than a diff: it is small, and a set
// that replaces the previous one cannot drift out of step with the tree the
// reader is actually looking at.
func SetCollapsedCollections(userEmail string, collapsed []string) error {
	if collapsed == nil {
		collapsed = []string{}
	}
	_, err := DB.Exec(`
		INSERT INTO user_preferences (user_id, collapsed_collections)
		VALUES ($1, $2)
		ON CONFLICT (user_id) DO UPDATE SET collapsed_collections = $2
	`, userEmail, pq.Array(collapsed))
	return err
}

// AchievementsData holds the client-managed achievement state.
type AchievementsData struct {
	Unlocked []string       `json:"unlocked"`
	Counters map[string]int `json:"counters"`
}

// GetAchievements returns the achievement state for the given user.
func GetAchievements(userEmail string) (*AchievementsData, error) {
	var raw []byte
	err := DB.QueryRow(
		`SELECT achievements FROM user_preferences WHERE user_id = $1`, userEmail,
	).Scan(&raw)
	if err == sql.ErrNoRows {
		return &AchievementsData{Unlocked: []string{}, Counters: map[string]int{}}, nil
	}
	if err != nil {
		return nil, err
	}
	var data AchievementsData
	if err := json.Unmarshal(raw, &data); err != nil {
		return &AchievementsData{Unlocked: []string{}, Counters: map[string]int{}}, nil
	}
	if data.Unlocked == nil {
		data.Unlocked = []string{}
	}
	if data.Counters == nil {
		data.Counters = map[string]int{}
	}
	return &data, nil
}

// SetAchievements persists the achievement state for the given user.
func SetAchievements(userEmail string, data *AchievementsData) error {
	raw, err := json.Marshal(data)
	if err != nil {
		return err
	}
	_, err = DB.Exec(`
		INSERT INTO user_preferences (user_id, achievements)
		VALUES ($1, $2)
		ON CONFLICT (user_id) DO UPDATE SET achievements = $2
	`, userEmail, raw)
	return err
}

// GetNotificationsSeenAt returns when the user last opened their notification
// inbox. The zero time means they never have, in which case every notification
// counts as unread.
func GetNotificationsSeenAt(userEmail string) (time.Time, error) {
	var seen sql.NullTime
	err := DB.QueryRow(
		`SELECT notifications_seen_at FROM user_preferences WHERE user_id = $1`,
		userEmail,
	).Scan(&seen)
	if err == sql.ErrNoRows {
		return time.Time{}, nil
	}
	if err != nil {
		return time.Time{}, err
	}
	return seen.Time, nil
}

// SetNotificationsSeenAt marks the inbox as read up to the given instant.
// It never moves the marker backwards: two tabs polling at once would
// otherwise resurrect notifications the user has already read.
func SetNotificationsSeenAt(userEmail string, at time.Time) error {
	_, err := DB.Exec(`
		INSERT INTO user_preferences (user_id, notifications_seen_at)
		VALUES ($1, $2)
		ON CONFLICT (user_id) DO UPDATE
		SET notifications_seen_at = GREATEST(
			EXCLUDED.notifications_seen_at,
			COALESCE(user_preferences.notifications_seen_at, EXCLUDED.notifications_seen_at)
		)
	`, userEmail, at)
	return err
}

// GetNotificationsClearedAt returns when the user last cleared their
// notification inbox; the zero time means never.
func GetNotificationsClearedAt(userEmail string) (time.Time, error) {
	var cleared sql.NullTime
	err := DB.QueryRow(
		`SELECT notifications_cleared_at FROM user_preferences WHERE user_id = $1`,
		userEmail,
	).Scan(&cleared)
	if err == sql.ErrNoRows {
		return time.Time{}, nil
	}
	if err != nil {
		return time.Time{}, err
	}
	return cleared.Time, nil
}

// ClearNotifications hides every inbox entry up to the given instant, and
// marks them read with it. Like the read-marker it never moves backwards.
func ClearNotifications(userEmail string, at time.Time) error {
	_, err := DB.Exec(`
		INSERT INTO user_preferences (user_id, notifications_cleared_at, notifications_seen_at)
		VALUES ($1, $2, $2)
		ON CONFLICT (user_id) DO UPDATE
		SET notifications_cleared_at = GREATEST(
			EXCLUDED.notifications_cleared_at,
			COALESCE(user_preferences.notifications_cleared_at, EXCLUDED.notifications_cleared_at)
		),
		notifications_seen_at = GREATEST(
			EXCLUDED.notifications_seen_at,
			COALESCE(user_preferences.notifications_seen_at, EXCLUDED.notifications_seen_at)
		)
	`, userEmail, at)
	return err
}

// ClearTourDismissed puts the welcome tour back, so Settings can offer to
// replay it. The flag was one-way until now: dismissing the tour once meant
// never seeing it again, with no route back for someone who wanted a refresher.
func ClearTourDismissed(userEmail string) error {
	_, err := DB.Exec(`
		INSERT INTO user_preferences (user_id, welcome_tour_dismissed)
		VALUES ($1, FALSE)
		ON CONFLICT (user_id) DO UPDATE SET welcome_tour_dismissed = FALSE
	`, userEmail)
	return err
}

// MaxUIPrefsBytes caps one account's appearance blob. The real payload is a
// few hundred bytes; the limit is here so a bug in a client cannot grow the
// row without bound.
const MaxUIPrefsBytes = 16 << 10

// GetUIPrefs returns the account's appearance preferences (theme, answer
// typography, highlight defaults, library density) as the client stored them.
//
// The blob is opaque on purpose: only the frontend can interpret these, and a
// server-side schema would have to be migrated in lockstep with every new
// control the settings page grows. An account that has never saved any reads
// as an empty object, which every client must already handle — that is what a
// fresh browser looks like.
func GetUIPrefs(userEmail string) ([]byte, error) {
	var raw []byte
	err := DB.QueryRow(
		`SELECT ui_prefs FROM user_preferences WHERE user_id = $1`, userEmail,
	).Scan(&raw)
	if err == sql.ErrNoRows {
		return []byte("{}"), nil
	}
	if err != nil {
		return nil, err
	}
	if len(raw) == 0 {
		return []byte("{}"), nil
	}
	return raw, nil
}

// SetUIPrefs replaces the account's appearance preferences.
//
// A whole-object write rather than a merge: the client holds the complete set
// in memory anyway, and a merge would leave no way to clear a preference back
// to its default.
func SetUIPrefs(userEmail string, raw []byte) error {
	if len(raw) == 0 {
		raw = []byte("{}")
	}
	_, err := DB.Exec(`
		INSERT INTO user_preferences (user_id, ui_prefs)
		VALUES ($1, $2)
		ON CONFLICT (user_id) DO UPDATE SET ui_prefs = $2
	`, userEmail, raw)
	return err
}

// GetTraceContentConsent reports whether the account has opted in to having
// its LLM content — its questions, the answers generated for it, and the text
// of its documents — exported to the external tracing service.
//
// A row that was never written counts as no consent.
func GetTraceContentConsent(userEmail string) (bool, error) {
	var consent bool
	err := DB.QueryRow(
		`SELECT trace_content_consent FROM user_preferences WHERE user_id = $1`,
		userEmail,
	).Scan(&consent)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return consent, nil
}

// SetTraceContentConsent records the account's tracing consent.
func SetTraceContentConsent(userEmail string, consent bool) error {
	_, err := DB.Exec(`
		INSERT INTO user_preferences (user_id, trace_content_consent)
		VALUES ($1, $2)
		ON CONFLICT (user_id) DO UPDATE SET trace_content_consent = $2
	`, userEmail, consent)
	return err
}

// TraceContentConsent reports whether every account named has opted in.
//
// One traced request can involve more than one account: the reader asking the
// question, and the owner of the library being searched when that library was
// shared with them. The answer is built out of both accounts' data, so both
// have to have agreed to it — one reader's opt-in cannot export the text of
// another's unpublished paper.
//
// Anything short of an affirmative yes from all of them is a no: an empty
// list, an account with no stored preference, or a lookup that failed.
func TraceContentConsent(userEmails ...string) bool {
	wanted := make(map[string]struct{}, len(userEmails))
	for _, email := range userEmails {
		if email == "" {
			// An unattributable party cannot have consented.
			return false
		}
		wanted[email] = struct{}{}
	}
	if len(wanted) == 0 || DB == nil {
		return false
	}

	distinct := make([]string, 0, len(wanted))
	for email := range wanted {
		distinct = append(distinct, email)
	}

	var consented int
	err := DB.QueryRow(`
		SELECT COUNT(*) FROM user_preferences
		WHERE user_id = ANY($1) AND trace_content_consent
	`, pq.Array(distinct)).Scan(&consented)
	if err != nil {
		logging.Errorf("[trace-consent] lookup failed, treating as no consent: %v", err)
		return false
	}
	return consented == len(distinct)
}
