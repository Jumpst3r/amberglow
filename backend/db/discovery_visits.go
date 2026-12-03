package db

import (
	"database/sql"
	"time"
)

// DiscoveryVisitGap is how long a reader must be away from a collection's
// feed before coming back counts as a new visit. Page loads within it are one
// session, so reloading the feed does not clear its "new" markers.
const DiscoveryVisitGap = 2 * time.Hour

// RecordDiscoveryVisit notes that the reader opened one collection's feed now,
// and returns the time of their previous visit: the line "new since your last
// visit" is drawn at. A zero time means there is no earlier visit, so nothing
// can be called new yet.
func RecordDiscoveryVisit(userID, collection string) (time.Time, error) {
	var prev sql.NullTime
	err := DB.QueryRow(`
		INSERT INTO discovery_visits (user_id, collection, seen_at)
		VALUES ($1, $2, NOW())
		ON CONFLICT (user_id, collection) DO UPDATE
		SET previous_seen_at = CASE
		        WHEN discovery_visits.seen_at < NOW() - make_interval(secs => $3)
		        THEN discovery_visits.seen_at
		        ELSE discovery_visits.previous_seen_at END,
		    seen_at = NOW()
		RETURNING previous_seen_at
	`, userID, collection, DiscoveryVisitGap.Seconds()).Scan(&prev)
	if err != nil {
		return time.Time{}, err
	}
	if !prev.Valid {
		return time.Time{}, nil
	}
	return prev.Time, nil
}

// GetDiscoveryPreviousVisit is the line RecordDiscoveryVisit last returned
// for this collection, without recording a visit: for the requests a page
// makes after loading the feed, which must mark the same papers new.
func GetDiscoveryPreviousVisit(userID, collection string) (time.Time, error) {
	var prev sql.NullTime
	err := DB.QueryRow(`
		SELECT previous_seen_at FROM discovery_visits WHERE user_id = $1 AND collection = $2
	`, userID, collection).Scan(&prev)
	if err == sql.ErrNoRows || (err == nil && !prev.Valid) {
		return time.Time{}, nil
	}
	if err != nil {
		return time.Time{}, err
	}
	return prev.Time, nil
}

// GetDiscoveryVisits returns when the reader last opened each collection's
// feed (seen_at), by collection name. A collection never opened is absent.
// The overview reads it to say what arrived since each feed was last open,
// without recording a visit of its own.
func GetDiscoveryVisits(userID string) (map[string]time.Time, error) {
	rows, err := DB.Query(`SELECT collection, seen_at FROM discovery_visits WHERE user_id = $1`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]time.Time{}
	for rows.Next() {
		var name string
		var at time.Time
		if err := rows.Scan(&name, &at); err != nil {
			return nil, err
		}
		out[name] = at
	}
	return out, rows.Err()
}
