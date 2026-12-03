package db

import (
	"database/sql"
	"strings"
	"time"

	"github.com/lib/pq"
)

// LibraryPickShownDays is how many days a pick may be on screen in the
// library before it retires from there. It stays in the Discover feed: being
// passed over at the top of the library is not a verdict on the paper.
const LibraryPickShownDays = 5

// LibraryPickMaxAge retires a pick however rarely it was seen: a
// recommendation that has been waiting this long is no longer news.
const LibraryPickMaxAge = 14 * 24 * time.Hour

// GetLibraryPicksEnabled reports whether the reader wants discovery picks in
// their library. A reader who never chose has them on.
func GetLibraryPicksEnabled(userID string) (bool, error) {
	var on bool
	err := DB.QueryRow(`SELECT library_picks FROM user_preferences WHERE user_id = $1`, userID).Scan(&on)
	if err == sql.ErrNoRows {
		return true, nil
	}
	if err != nil {
		return true, err
	}
	return on, nil
}

// SetLibraryPicksEnabled records the reader's choice.
func SetLibraryPicksEnabled(userID string, on bool) error {
	_, err := DB.Exec(`
		INSERT INTO user_preferences (user_id, library_picks)
		VALUES ($1, $2)
		ON CONFLICT (user_id) DO UPDATE SET library_picks = EXCLUDED.library_picks
	`, userID, on)
	return err
}

// RetiredLibraryPicks returns the lower-cased DOIs that have had their time at
// the top of the library: shown on LibraryPickShownDays days, or first shown
// more than LibraryPickMaxAge ago.
func RetiredLibraryPicks(userID string) (map[string]bool, error) {
	rows, err := DB.Query(`
		SELECT doi FROM library_pick_impressions
		WHERE user_id = $1
		  AND (shown_days >= $2 OR first_shown_at < NOW() - make_interval(secs => $3))
	`, userID, LibraryPickShownDays, LibraryPickMaxAge.Seconds())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var doi string
		if err := rows.Scan(&doi); err != nil {
			return nil, err
		}
		out[doi] = true
	}
	return out, rows.Err()
}

// RecordLibraryPickImpressions notes that these picks were on screen today.
// A day counts once however many times the library is opened in it.
func RecordLibraryPickImpressions(userID string, dois []string) error {
	clean := make([]string, 0, len(dois))
	seen := map[string]bool{}
	for _, d := range dois {
		k := strings.ToLower(strings.TrimSpace(d))
		if k == "" || seen[k] {
			continue
		}
		seen[k] = true
		clean = append(clean, k)
	}
	if len(clean) == 0 {
		return nil
	}
	_, err := DB.Exec(`
		INSERT INTO library_pick_impressions (user_id, doi)
		SELECT $1, d FROM unnest($2::text[]) AS d
		ON CONFLICT (user_id, doi) DO UPDATE
		SET shown_days = library_pick_impressions.shown_days + 1,
		    last_shown_on = CURRENT_DATE
		WHERE library_pick_impressions.last_shown_on < CURRENT_DATE
	`, userID, pq.Array(clean))
	return err
}

// PruneLibraryPickImpressions forgets impressions long past retirement, so the
// table holds what can still matter and not every paper ever shown.
func PruneLibraryPickImpressions(age time.Duration) error {
	_, err := DB.Exec(`DELETE FROM library_pick_impressions WHERE first_shown_at < NOW() - make_interval(secs => $1)`, age.Seconds())
	return err
}

// LibraryPickFingerprint is what a collection's top picks depend on that can
// change between two reads: when its ranking was made, and the reader's
// answers to its papers. Two equal fingerprints mean a strip built from the
// first read is still the strip for the second, without rebuilding the feed.
type LibraryPickFingerprint struct {
	RankedAt       time.Time
	Feedback       int
	LastFeedbackAt time.Time
}

// GetLibraryPickFingerprint reads one collection's fingerprint in a single
// round trip. A collection never ranked has a zero RankedAt.
func GetLibraryPickFingerprint(userID, collection string) (LibraryPickFingerprint, error) {
	var fp LibraryPickFingerprint
	var rankedAt, lastAt sql.NullTime
	err := DB.QueryRow(`
		SELECT
			(SELECT created_at FROM discovery_insights WHERE user_id = $1 AND collection = $2),
			(SELECT COUNT(*) FROM discovery_feedback WHERE user_id = $1 AND collection = $2),
			(SELECT MAX(created_at) FROM discovery_feedback WHERE user_id = $1 AND collection = $2)
	`, userID, collection).Scan(&rankedAt, &fp.Feedback, &lastAt)
	if err != nil {
		return fp, err
	}
	if rankedAt.Valid {
		fp.RankedAt = rankedAt.Time
	}
	if lastAt.Valid {
		fp.LastFeedbackAt = lastAt.Time
	}
	return fp, nil
}
