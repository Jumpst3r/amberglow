package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/lib/pq"
)

// ── Saved topic watches ─────────────────────────────────────────────────────
//
// See migration 000106. A watch is a query a reader keeps for one collection;
// its matches are looked up daily and offered in that collection's feed as the
// watch lane.

// ErrWatchExists is returned when the reader already watches the same query
// for the same collection.
var ErrWatchExists = errors.New("db: that topic is already watched here")

// DiscoveryWatch is one saved topic watch.
type DiscoveryWatch struct {
	ID         int64      `json:"id"`
	UserID     string     `json:"-"`
	Collection string     `json:"collection"`
	Query      string     `json:"query"`
	CreatedAt  time.Time  `json:"created_at"`
	CheckedAt  *time.Time `json:"checked_at,omitempty"`
	Paused     bool       `json:"paused"`
	LastError  string     `json:"last_error,omitempty"`
	// Matches is how many of its current matches could reach the feed (not
	// owned, not answered for in its collection). Set by ListDiscoveryWatches.
	Matches int `json:"matches"`
}

const watchColumns = `w.id, w.user_id, w.collection, w.query, w.created_at, w.checked_at, w.paused, w.last_error`

func scanWatch(row interface{ Scan(...any) error }, extra ...any) (DiscoveryWatch, error) {
	var w DiscoveryWatch
	var checked sql.NullTime
	dest := append([]any{&w.ID, &w.UserID, &w.Collection, &w.Query, &w.CreatedAt, &checked, &w.Paused, &w.LastError}, extra...)
	if err := row.Scan(dest...); err != nil {
		return w, err
	}
	if checked.Valid {
		t := checked.Time
		w.CheckedAt = &t
	}
	return w, nil
}

// CreateDiscoveryWatch saves a new watch.
func CreateDiscoveryWatch(userID, collection, query string) (*DiscoveryWatch, error) {
	w, err := scanWatch(DB.QueryRow(`
		INSERT INTO discovery_watches AS w (user_id, collection, query) VALUES ($1, $2, $3)
		RETURNING `+watchColumns, userID, collection, query))
	if IsUniqueViolation(err) {
		return nil, ErrWatchExists
	}
	if err != nil {
		return nil, err
	}
	return &w, nil
}

// ErrWatchLimit means the reader already keeps as many watches as allowed.
var ErrWatchLimit = errors.New("too many topic watches")

// CreateDiscoveryWatchUpTo saves a new watch unless the reader already keeps
// max of them (ErrWatchLimit). The count and the insert run under a lock on
// the reader, so requests sent together cannot each find room for one more.
func CreateDiscoveryWatchUpTo(userID, collection, query string, max int) (*DiscoveryWatch, error) {
	tx, err := DB.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() //nolint:errcheck
	if _, err := tx.Exec(`SELECT pg_advisory_xact_lock(hashtext('discovery_watches:' || $1))`, userID); err != nil {
		return nil, err
	}
	var n int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM discovery_watches WHERE user_id = $1`, userID).Scan(&n); err != nil {
		return nil, err
	}
	if n >= max {
		return nil, ErrWatchLimit
	}
	w, err := scanWatch(tx.QueryRow(`
		INSERT INTO discovery_watches AS w (user_id, collection, query) VALUES ($1, $2, $3)
		RETURNING `+watchColumns, userID, collection, query))
	if IsUniqueViolation(err) {
		return nil, ErrWatchExists
	}
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &w, nil
}

// CountDiscoveryWatches is how many watches a reader keeps.
func CountDiscoveryWatches(userID string) (int, error) {
	var n int
	err := DB.QueryRow(`SELECT COUNT(*) FROM discovery_watches WHERE user_id = $1`, userID).Scan(&n)
	return n, err
}

// GetDiscoveryWatch returns one of the reader's watches, nil when it is not
// theirs or does not exist.
func GetDiscoveryWatch(userID string, id int64) (*DiscoveryWatch, error) {
	w, err := scanWatch(DB.QueryRow(`SELECT `+watchColumns+` FROM discovery_watches w WHERE w.id = $1 AND w.user_id = $2`, id, userID))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &w, nil
}

// ListDiscoveryWatches returns the reader's watches by collection and query,
// each with how many of its matches could reach the feed.
func ListDiscoveryWatches(userID string) ([]DiscoveryWatch, error) {
	rows, err := DB.Query(`
		WITH owned AS (
			SELECT DISTINCT LOWER(d.doi) AS doi FROM documents d
			WHERE d.doi <> '' AND `+accessibleDocsPredicate+`
		)
		SELECT `+watchColumns+`,
		       (SELECT COUNT(*) FROM discovery_watch_items i
		        WHERE i.watch_id = w.id
		          AND i.doi NOT IN (SELECT doi FROM owned)
		          AND NOT EXISTS (SELECT 1 FROM discovery_feedback f
		                          WHERE f.user_id = w.user_id AND f.collection = w.collection AND f.doi = i.doi))
		FROM discovery_watches w
		WHERE w.user_id = $1
		ORDER BY LOWER(w.collection), LOWER(w.query), w.id
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []DiscoveryWatch{}
	for rows.Next() {
		var n int
		w, err := scanWatch(rows, &n)
		if err != nil {
			return nil, err
		}
		w.Matches = n
		out = append(out, w)
	}
	return out, rows.Err()
}

// UpdateDiscoveryWatch changes a watch's query, collection and/or paused
// state. A new query is a new watch in all but name, and a new collection is
// a different bar to clear (its matches were filtered against the old one's
// subject): either way the old matches go, and the watch is due a lookup at
// once. Reports whether the watch exists and is the reader's.
func UpdateDiscoveryWatch(userID string, id int64, query, collection *string, paused *bool) (bool, error) {
	tx, err := DB.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback() //nolint:errcheck
	var curQuery, curCollection string
	if err := tx.QueryRow(`SELECT query, collection FROM discovery_watches WHERE id = $1 AND user_id = $2 FOR UPDATE`,
		id, userID).Scan(&curQuery, &curCollection); err != nil {
		if err == sql.ErrNoRows {
			return false, nil
		}
		return false, err
	}
	nextQuery, nextCollection := curQuery, curCollection
	if query != nil {
		nextQuery = *query
	}
	if collection != nil {
		nextCollection = *collection
	}
	if nextQuery != curQuery || nextCollection != curCollection {
		if _, err := tx.Exec(`UPDATE discovery_watches SET query = $2, collection = $3, checked_at = NULL, last_error = '' WHERE id = $1`,
			id, nextQuery, nextCollection); err != nil {
			if IsUniqueViolation(err) {
				return true, ErrWatchExists
			}
			return false, err
		}
		if _, err := tx.Exec(`DELETE FROM discovery_watch_items WHERE watch_id = $1`, id); err != nil {
			return false, err
		}
	}
	if paused != nil {
		if _, err := tx.Exec(`UPDATE discovery_watches SET paused = $2 WHERE id = $1`, id, *paused); err != nil {
			return false, err
		}
	}
	return true, tx.Commit()
}

// DeleteDiscoveryWatch removes a watch and its matches, reporting whether it
// was the reader's.
func DeleteDiscoveryWatch(userID string, id int64) (bool, error) {
	res, err := DB.Exec(`DELETE FROM discovery_watches WHERE id = $1 AND user_id = $2`, id, userID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// ListDueDiscoveryWatches returns unpaused watches not checked within
// interval, longest-waiting first, at most limit, across the readers the
// scheduled discovery work serves (an absent reader's watches wait for them
// rather than taking the slots of present ones).
func ListDueDiscoveryWatches(interval time.Duration, limit int) ([]DiscoveryWatch, error) {
	rows, err := DB.Query(`
		SELECT `+watchColumns+` FROM discovery_watches w
		JOIN users u ON u.user_id = w.user_id
		WHERE NOT w.paused AND (w.checked_at IS NULL OR w.checked_at < NOW() - make_interval(secs => $1))
		  AND `+discoveryActiveUser+`
		ORDER BY w.checked_at NULLS FIRST, w.id
		LIMIT $2
	`, interval.Seconds(), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DiscoveryWatch
	for rows.Next() {
		w, err := scanWatch(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

// MarkDiscoveryWatchChecked stamps a watch as looked up, with the error the
// lookup ended in ("" for none).
func MarkDiscoveryWatchChecked(id int64, lookupErr string) error {
	if len(lookupErr) > 300 {
		lookupErr = lookupErr[:300]
	}
	_, err := DB.Exec(`UPDATE discovery_watches SET checked_at = NOW(), last_error = $2 WHERE id = $1`, id, lookupErr)
	return err
}

// WatchItem is one match of a watch.
type WatchItem struct {
	DOI       string `json:"doi"`
	Title     string `json:"title"`
	Authors   string `json:"authors"`
	PubYear   string `json:"pub_year"`
	PubDate   string `json:"pub_date"`
	Venue     string `json:"venue"`
	VenueType string `json:"venue_type"`
	// CitedBy is -1 when unknown.
	CitedBy     int       `json:"cited_by"`
	Rank        int       `json:"rank"`
	FirstSeenAt time.Time `json:"first_seen_at"`
}

// ReplaceDiscoveryWatchItems stores a fresh lookup of one watch, replacing the
// previous one, and stamps the watch checked. A match that was already there
// keeps its first_seen_at. It returns the matches not stored before. A watch
// deleted while the lookup ran stores nothing.
func ReplaceDiscoveryWatchItems(watchID int64, items []WatchItem) ([]WatchItem, error) {
	tx, err := DB.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() //nolint:errcheck

	var locked int64
	if err := tx.QueryRow(`SELECT id FROM discovery_watches WHERE id = $1 FOR UPDATE`, watchID).Scan(&locked); err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	firstSeen := map[string]time.Time{}
	rows, err := tx.Query(`SELECT doi, first_seen_at FROM discovery_watch_items WHERE watch_id = $1`, watchID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var doi string
		var at time.Time
		if err := rows.Scan(&doi, &at); err != nil {
			rows.Close()
			return nil, err
		}
		firstSeen[doi] = at
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`DELETE FROM discovery_watch_items WHERE watch_id = $1`, watchID); err != nil {
		return nil, err
	}

	var fresh []WatchItem
	seen := map[string]bool{}
	for _, it := range items {
		doi := strings.ToLower(strings.TrimSpace(it.DOI))
		if doi == "" || seen[doi] {
			continue
		}
		seen[doi] = true
		var cited sql.NullInt64
		if it.CitedBy >= 0 {
			cited = sql.NullInt64{Int64: int64(it.CitedBy), Valid: true}
		}
		var at sql.NullTime
		if t, ok := firstSeen[doi]; ok {
			at = sql.NullTime{Time: t, Valid: true}
		}
		if _, err := tx.Exec(`
			INSERT INTO discovery_watch_items (watch_id, doi, title, authors, pub_year, pub_date, venue,
			                                   venue_type, cited_by, rank, first_seen_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, COALESCE($11::timestamptz, NOW()))
		`, watchID, doi, it.Title, it.Authors, it.PubYear, it.PubDate, it.Venue, it.VenueType, cited, it.Rank, at); err != nil {
			return nil, err
		}
		if !at.Valid {
			it.DOI = doi
			fresh = append(fresh, it)
		}
	}
	if _, err := tx.Exec(`UPDATE discovery_watches SET checked_at = NOW(), last_error = '' WHERE id = $1`, watchID); err != nil {
		return nil, err
	}
	return fresh, tx.Commit()
}

// WatchRankScale is the rank a watch's last kept match has; GetWatchCandidates
// maps rank 1..WatchRankScale onto a Strength of 100 down to a few points.
const WatchRankScale = 30

// GetWatchCandidates returns the matches of one collection's unpaused watches
// that can still reach its feed, one row per paper. Strength is 0-100 by best
// rank (100 for a top match), and Watches lists every query that matched.
func GetWatchCandidates(userID, collection string) ([]DiscoveryCandidate, error) {
	rows, err := DB.Query(`
		WITH `+laneExclusionsCTE+`
		SELECT i.doi, MAX(i.title), MAX(i.authors), MAX(i.pub_year), MAX(i.venue), MAX(i.venue_type),
		       COALESCE(MAX(i.cited_by), -1), MIN(i.rank), MIN(i.first_seen_at),
		       array_agg(DISTINCT w.query ORDER BY w.query)
		FROM discovery_watch_items i
		JOIN discovery_watches w ON w.id = i.watch_id
		WHERE w.user_id = $1 AND w.collection = $2 AND NOT w.paused
		  AND i.doi NOT IN (SELECT doi FROM owned)
		  AND i.doi NOT IN (SELECT doi FROM handled)
		GROUP BY i.doi
		ORDER BY MIN(i.rank), i.doi
	`, userID, collection)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DiscoveryCandidate
	for rows.Next() {
		var c DiscoveryCandidate
		var rank int
		var queries []string
		if err := rows.Scan(&c.DOI, &c.Title, &c.Authors, &c.PubYear, &c.Venue, &c.VenueType,
			&c.CitedBy, &rank, &c.FirstSeenAt, pq.Array(&queries)); err != nil {
			return nil, err
		}
		c.Lane, c.Lanes, c.Watches = LaneWatch, []string{LaneWatch}, queries
		c.Seeds = []DiscoverySeed{}
		c.Strength = watchStrength(rank)
		out = append(out, c)
	}
	return out, rows.Err()
}

func watchStrength(rank int) int {
	if rank < 1 {
		rank = 1
	}
	if rank > WatchRankScale {
		rank = WatchRankScale
	}
	return 100 - (rank-1)*100/WatchRankScale
}

// RecentWatchMatch is a watch match first seen after some moment, for the
// digest.
type RecentWatchMatch struct {
	WatchItem
	Query      string `json:"query"`
	Collection string `json:"collection"`
}

// ListRecentWatchMatches returns matches of the reader's unpaused watches
// first seen after since that are not owned or answered for, best-ranked
// first, at most limit.
func ListRecentWatchMatches(userID string, since time.Time, limit int) ([]RecentWatchMatch, error) {
	rows, err := DB.Query(`
		WITH owned AS (
			SELECT DISTINCT LOWER(d.doi) AS doi FROM documents d
			WHERE d.doi <> '' AND `+accessibleDocsPredicate+`
		)
		SELECT i.doi, i.title, i.authors, i.pub_year, i.pub_date, i.venue, i.venue_type,
		       COALESCE(i.cited_by, -1), i.rank, i.first_seen_at, w.query, w.collection
		FROM discovery_watch_items i
		JOIN discovery_watches w ON w.id = i.watch_id
		WHERE w.user_id = $1 AND NOT w.paused AND i.first_seen_at > $2
		  AND i.doi NOT IN (SELECT doi FROM owned)
		  AND NOT EXISTS (SELECT 1 FROM discovery_feedback f
		                  WHERE f.user_id = w.user_id AND f.collection = w.collection AND f.doi = i.doi)
		ORDER BY i.rank, i.first_seen_at DESC, i.doi
		LIMIT $3
	`, userID, since, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RecentWatchMatch
	for rows.Next() {
		var m RecentWatchMatch
		if err := rows.Scan(&m.DOI, &m.Title, &m.Authors, &m.PubYear, &m.PubDate, &m.Venue, &m.VenueType,
			&m.CitedBy, &m.Rank, &m.FirstSeenAt, &m.Query, &m.Collection); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// GetDiscoveryWatchSuggestions returns the cached suggested queries for a
// collection and when they were made; nil when none are cached.
func GetDiscoveryWatchSuggestions(userID, collection string) ([]string, time.Time, error) {
	var raw []byte
	var at time.Time
	err := DB.QueryRow(`SELECT queries, created_at FROM discovery_watch_suggestions WHERE user_id = $1 AND collection = $2`,
		userID, collection).Scan(&raw, &at)
	if err == sql.ErrNoRows {
		return nil, time.Time{}, nil
	}
	if err != nil {
		return nil, time.Time{}, err
	}
	var qs []string
	if err := json.Unmarshal(raw, &qs); err != nil {
		return nil, time.Time{}, nil
	}
	if qs == nil {
		qs = []string{}
	}
	return qs, at, nil
}

// SaveDiscoveryWatchSuggestions caches suggested queries for a collection.
func SaveDiscoveryWatchSuggestions(userID, collection string, queries []string) error {
	if queries == nil {
		queries = []string{}
	}
	b, err := json.Marshal(queries)
	if err != nil {
		return err
	}
	_, err = DB.Exec(`
		INSERT INTO discovery_watch_suggestions (user_id, collection, queries, created_at) VALUES ($1, $2, $3, NOW())
		ON CONFLICT (user_id, collection) DO UPDATE SET queries = EXCLUDED.queries, created_at = NOW()
	`, userID, collection, b)
	return err
}
