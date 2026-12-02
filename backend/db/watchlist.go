package db

import (
	"database/sql"
	"sort"
	"time"
)

// ── The watching page ───────────────────────────────────────────────────────
//
// Topic watches and followed authors each feed the collections' discovery
// feeds. The watching page reads the same two stores side by side, as one
// list of work the reader asked to be told about, so it needs them merged
// (a paper that matched a watch and was written by a followed author is one
// row with two sources) and a line to call papers "new" against.

// WatchlistSource is one reason a paper is on the watching page: a topic
// watch it matched, or a followed author who wrote it.
type WatchlistSource struct {
	// Kind is "topic" or "author".
	Kind string `json:"kind"`
	// WatchID and Query are set for a topic.
	WatchID int64  `json:"watch_id,omitempty"`
	Query   string `json:"query,omitempty"`
	// AuthorID and Name are set for an author.
	AuthorID string `json:"author_id,omitempty"`
	Name     string `json:"name,omitempty"`
	// Collection is the watch's collection, or the one the follow was made
	// from (nil when the follow has none).
	Collection *string `json:"collection"`
}

// WatchlistItem is one paper on the watching page.
type WatchlistItem struct {
	DOI       string `json:"doi"`
	Title     string `json:"title"`
	Authors   string `json:"authors"`
	PubYear   string `json:"pub_year"`
	PubDate   string `json:"pub_date"`
	Venue     string `json:"venue"`
	VenueType string `json:"venue_type"`
	// CitedBy is -1 when unknown.
	CitedBy int `json:"cited_by"`
	// FirstSeenAt is when the first of its sources found it.
	FirstSeenAt time.Time         `json:"first_seen_at"`
	Sources     []WatchlistSource `json:"sources"`
	// IsNew is set by the caller, against the reader's previous visit.
	IsNew bool `json:"is_new"`
}

// watchlistAuthorWorks caps the followed authors' works read for the page.
const watchlistAuthorWorks = 400

// ListWatchlistItems returns the papers the reader's unpaused topic watches
// and followed authors currently offer, one row per paper, most recently
// found first. A paper is left out when it is in the library, or when the
// reader has answered for it: in the watch's collection for a topic match
// (what keeps it out of that collection's feed), in any collection for an
// author's work (which is offered to several).
func ListWatchlistItems(userID string) ([]WatchlistItem, error) {
	byDOI := map[string]*WatchlistItem{}
	var order []string
	add := func(it WatchlistItem, src WatchlistSource) {
		cur, ok := byDOI[it.DOI]
		if !ok {
			it.Sources = []WatchlistSource{src}
			byDOI[it.DOI] = &it
			order = append(order, it.DOI)
			return
		}
		cur.Sources = append(cur.Sources, src)
		if it.FirstSeenAt.Before(cur.FirstSeenAt) {
			cur.FirstSeenAt = it.FirstSeenAt
		}
		if cur.Title == "" {
			cur.Title = it.Title
		}
		if cur.Authors == "" {
			cur.Authors = it.Authors
		}
		if cur.Venue == "" {
			cur.Venue, cur.VenueType = it.Venue, it.VenueType
		}
		if cur.PubDate == "" {
			cur.PubDate = it.PubDate
		}
		if cur.PubYear == "" {
			cur.PubYear = it.PubYear
		}
		if cur.CitedBy < 0 {
			cur.CitedBy = it.CitedBy
		}
	}

	const owned = `
		WITH owned AS (
			SELECT DISTINCT LOWER(d.doi) AS doi FROM documents d
			WHERE d.doi <> '' AND ` + accessibleDocsPredicate + `
		)`

	rows, err := DB.Query(owned+`
		SELECT i.doi, i.title, i.authors, i.pub_year, i.pub_date, i.venue, i.venue_type,
		       COALESCE(i.cited_by, -1), i.first_seen_at, w.id, w.query, w.collection
		FROM discovery_watch_items i
		JOIN discovery_watches w ON w.id = i.watch_id
		WHERE w.user_id = $1 AND NOT w.paused
		  AND i.doi NOT IN (SELECT doi FROM owned)
		  AND NOT EXISTS (SELECT 1 FROM discovery_feedback f
		                  WHERE f.user_id = w.user_id AND f.collection = w.collection AND f.doi = i.doi)
		ORDER BY i.rank, w.id, i.doi
	`, userID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var it WatchlistItem
		var src WatchlistSource
		var col string
		if err := rows.Scan(&it.DOI, &it.Title, &it.Authors, &it.PubYear, &it.PubDate, &it.Venue, &it.VenueType,
			&it.CitedBy, &it.FirstSeenAt, &src.WatchID, &src.Query, &col); err != nil {
			rows.Close()
			return nil, err
		}
		src.Kind, src.Collection = "topic", &col
		add(it, src)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rows, err = DB.Query(owned+`
		SELECT w.doi, w.title, w.authors, w.pub_year, w.pub_date, w.venue, w.venue_type,
		       COALESCE(w.cited_by, -1), w.first_seen_at, a.author_id, a.name
		FROM followed_author_works w
		JOIN followed_authors a ON a.user_id = w.user_id AND a.author_id = w.author_id
		WHERE w.user_id = $1 AND w.doi NOT IN (SELECT doi FROM owned)
		  AND NOT EXISTS (SELECT 1 FROM discovery_feedback f WHERE f.user_id = w.user_id AND f.doi = w.doi)
		ORDER BY NULLIF(w.pub_date, '') DESC NULLS LAST, w.pub_year DESC, w.doi, a.author_id
		LIMIT $2
	`, userID, watchlistAuthorWorks)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var it WatchlistItem
		var src WatchlistSource
		if err := rows.Scan(&it.DOI, &it.Title, &it.Authors, &it.PubYear, &it.PubDate, &it.Venue, &it.VenueType,
			&it.CitedBy, &it.FirstSeenAt, &src.AuthorID, &src.Name); err != nil {
			rows.Close()
			return nil, err
		}
		// A follow is not tied to a collection, so its source names none.
		src.Kind = "author"
		add(it, src)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	out := make([]WatchlistItem, 0, len(order))
	for _, doi := range order {
		out = append(out, *byDOI[doi])
	}
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].FirstSeenAt.Equal(out[j].FirstSeenAt) {
			return out[i].FirstSeenAt.After(out[j].FirstSeenAt)
		}
		if out[i].PubDate != out[j].PubDate {
			return out[i].PubDate > out[j].PubDate
		}
		return out[i].DOI < out[j].DOI
	})
	return out, nil
}

// WatchlistVisit is when the reader last opened the watching page (SeenAt)
// and the visit before that (Previous); both are zero when unknown.
type WatchlistVisit struct {
	SeenAt   time.Time
	Previous time.Time
}

// RecordWatchlistVisit notes that the reader is on the watching page now. As
// with a collection's feed, page loads within DiscoveryVisitGap are one
// visit, so the papers that were new when it began stay marked new until it
// ends.
func RecordWatchlistVisit(userID string) (WatchlistVisit, error) {
	var v WatchlistVisit
	var prev sql.NullTime
	err := DB.QueryRow(`
		INSERT INTO watchlist_visits (user_id, seen_at) VALUES ($1, NOW())
		ON CONFLICT (user_id) DO UPDATE
		SET previous_seen_at = CASE
		        WHEN watchlist_visits.seen_at < NOW() - make_interval(secs => $2)
		        THEN watchlist_visits.seen_at
		        ELSE watchlist_visits.previous_seen_at END,
		    seen_at = NOW()
		RETURNING seen_at, previous_seen_at
	`, userID, DiscoveryVisitGap.Seconds()).Scan(&v.SeenAt, &prev)
	if err != nil {
		return WatchlistVisit{}, err
	}
	if prev.Valid {
		v.Previous = prev.Time
	}
	return v, nil
}

// GetWatchlistVisit reads the reader's visits without recording one.
func GetWatchlistVisit(userID string) (WatchlistVisit, error) {
	var v WatchlistVisit
	var prev sql.NullTime
	err := DB.QueryRow(`SELECT seen_at, previous_seen_at FROM watchlist_visits WHERE user_id = $1`, userID).Scan(&v.SeenAt, &prev)
	if err == sql.ErrNoRows {
		return WatchlistVisit{}, nil
	}
	if err != nil {
		return WatchlistVisit{}, err
	}
	if prev.Valid {
		v.Previous = prev.Time
	}
	return v, nil
}
