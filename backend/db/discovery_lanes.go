package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/lib/pq"
)

// ── Discovery lanes beyond "cites this collection" ──────────────────────────
//
// See migration 000104 for what each lane is. Every query here answers for one
// collection subtree, and drops what the reader already owns anywhere in their
// library or has already answered for in this collection, exactly as the
// citing-paper candidates do. A row that could never reach a feed is not a
// candidate.

// laneExclusionsCTE defines owned (lower-cased DOIs in the library) and
// handled (verdicts in collection $2) for the lane queries. $1 is the user.
const laneExclusionsCTE = `
owned AS (
	SELECT DISTINCT LOWER(d.doi) AS doi
	FROM documents d
	WHERE d.doi <> '' AND ` + accessibleDocsPredicate + `
),
handled AS (
	SELECT doi FROM discovery_feedback WHERE user_id = $1 AND collection = $2
)`

// FoundationMinCiters is how many of a collection's papers must cite a
// reference before it is offered as a foundation. One paper's bibliography is
// that paper's business; two or more citing the same work is a pattern.
const FoundationMinCiters = 2

// foundationQuery finds the references the collection's papers keep citing
// that the reader does not hold. Only references resolved to a DOI can be
// grouped (two reference strings are the same work when their DOIs agree),
// and a reference the parser matched to a document the reader can see is held
// even when its DOI was not recorded.
const foundationQuery = `
WITH scoped AS (
	SELECT d.id, d.description, d.read_later, d.read_pages_max, d.created_at
	FROM documents d
	WHERE ` + accessibleDocsPredicate + ` AND ` + scopedCollectionPredicate + `
),
acc AS (
	SELECT d.id FROM documents d WHERE ` + accessibleDocsPredicate + `
),
` + laneExclusionsCTE + `,
refs AS (
	SELECT LOWER(c.reference_doi) AS doi_key,
	       c.reference_doi        AS doi_raw,
	       s.id                   AS doc_id,
	       s.description          AS doc_title,
	       NULLIF(c.parsed_title, '')   AS title,
	       NULLIF(c.parsed_authors, '') AS authors,
	       NULLIF(c.parsed_year, '')    AS pub_year,
	       s.read_later, s.read_pages_max, s.created_at, c.created_at AS seen_at
	FROM document_citations c
	JOIN scoped s ON s.id = c.document_id
	WHERE COALESCE(c.reference_doi, '') <> ''
	  AND LOWER(c.reference_doi) NOT IN (SELECT doi FROM owned)
	  AND LOWER(c.reference_doi) NOT IN (SELECT doi FROM handled)
	  AND (c.matched_doc_id IS NULL OR c.matched_doc_id NOT IN (SELECT id FROM acc))
)
SELECT MIN(doi_raw), COALESCE(MAX(title), ''), COALESCE(MAX(authors), ''), COALESCE(MAX(pub_year), ''),
       COUNT(DISTINCT doc_id) AS n,
       BOOL_OR(read_later), BOOL_OR(read_pages_max > 0), MAX(created_at),
       -- A foundation is "new" from the moment its second citer arrived,
       -- approximated by the newest reference row.
       MAX(seen_at),
       jsonb_agg(DISTINCT jsonb_build_object('doc_id', doc_id::text, 'title', doc_title))
FROM refs
GROUP BY doi_key
HAVING COUNT(DISTINCT doc_id) >= $3
ORDER BY n DESC, doi_key
LIMIT $4
`

// GetFoundationCandidates returns the collection's missing foundations as
// discovery candidates: Seeds are the collection's papers citing each one.
func GetFoundationCandidates(userID, collection string, limit int) ([]DiscoveryCandidate, error) {
	rows, err := DB.Query(foundationQuery, userID, collection, FoundationMinCiters, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DiscoveryCandidate
	for rows.Next() {
		var c DiscoveryCandidate
		var newestSeed, seen sql.NullTime
		var seeds []byte
		if err := rows.Scan(&c.DOI, &c.Title, &c.Authors, &c.PubYear, &c.Overlap,
			&c.SeedReadLater, &c.SeedOpened, &newestSeed, &seen, &seeds); err != nil {
			return nil, err
		}
		if newestSeed.Valid {
			c.NewestSeedAt = newestSeed.Time
		}
		if seen.Valid {
			c.FirstSeenAt = seen.Time
		}
		if err := json.Unmarshal(seeds, &c.Seeds); err != nil {
			return nil, err
		}
		c.CitedBy = -1
		c.Lane, c.Lanes, c.Strength = LaneFoundation, []string{LaneFoundation}, c.Overlap
		out = append(out, c)
	}
	return out, rows.Err()
}

// LaneItem is one looked-up lane row (coupling or related) for storage.
type LaneItem struct {
	DOI       string
	Title     string
	Authors   string
	PubYear   string
	Venue     string
	VenueType string
	// CitedBy is the paper's own citation count, -1 when unknown.
	CitedBy  int
	Strength int
	Seeds    []DiscoverySeed
}

// ReplaceLaneItems stores a fresh lookup of one lane for one collection,
// replacing the previous one. A paper that was already there keeps its
// first_seen_at, so a weekly refresh does not mark the whole lane new again.
func ReplaceLaneItems(userID, collection, lane string, items []LaneItem) error {
	tx, err := DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck

	firstSeen := map[string]time.Time{}
	rows, err := tx.Query(`SELECT doi, first_seen_at FROM discovery_lane_items
		WHERE user_id = $1 AND collection = $2 AND lane = $3`, userID, collection, lane)
	if err != nil {
		return err
	}
	for rows.Next() {
		var doi string
		var at time.Time
		if err := rows.Scan(&doi, &at); err != nil {
			rows.Close()
			return err
		}
		firstSeen[doi] = at
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	if _, err := tx.Exec(`DELETE FROM discovery_lane_items WHERE user_id = $1 AND collection = $2 AND lane = $3`,
		userID, collection, lane); err != nil {
		return err
	}
	stmt, err := tx.Prepare(`
		INSERT INTO discovery_lane_items (user_id, collection, lane, doi, title, authors, pub_year,
		                                  venue, venue_type, cited_by, strength, seeds, first_seen_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, COALESCE($13::timestamptz, NOW()))
		ON CONFLICT DO NOTHING`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, it := range items {
		doi := strings.ToLower(strings.TrimSpace(it.DOI))
		if doi == "" {
			continue
		}
		seeds := it.Seeds
		if seeds == nil {
			seeds = []DiscoverySeed{}
		}
		seedsJSON, err := json.Marshal(seeds)
		if err != nil {
			return err
		}
		var cited sql.NullInt64
		if it.CitedBy >= 0 {
			cited = sql.NullInt64{Int64: int64(it.CitedBy), Valid: true}
		}
		var seen sql.NullTime
		if at, ok := firstSeen[doi]; ok {
			seen = sql.NullTime{Time: at, Valid: true}
		}
		if _, err := stmt.Exec(userID, collection, lane, doi, it.Title, it.Authors, it.PubYear,
			it.Venue, it.VenueType, cited, it.Strength, seedsJSON, seen); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// GetLaneItemCandidates returns the stored coupling and related rows for one
// collection that can still reach its feed.
func GetLaneItemCandidates(userID, collection string) ([]DiscoveryCandidate, error) {
	rows, err := DB.Query(`
		WITH `+laneExclusionsCTE+`
		SELECT li.doi, li.title, li.authors, li.pub_year, li.venue, li.venue_type,
		       COALESCE(li.cited_by, -1), li.lane, li.strength, li.seeds, li.first_seen_at
		FROM discovery_lane_items li
		WHERE li.user_id = $1 AND li.collection = $2
		  AND li.doi NOT IN (SELECT doi FROM owned)
		  AND li.doi NOT IN (SELECT doi FROM handled)
		ORDER BY li.lane, li.strength DESC, li.doi
	`, userID, collection)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DiscoveryCandidate
	for rows.Next() {
		var c DiscoveryCandidate
		var seeds []byte
		if err := rows.Scan(&c.DOI, &c.Title, &c.Authors, &c.PubYear, &c.Venue, &c.VenueType,
			&c.CitedBy, &c.Lane, &c.Strength, &seeds, &c.FirstSeenAt); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(seeds, &c.Seeds); err != nil {
			return nil, err
		}
		if c.Seeds == nil {
			c.Seeds = []DiscoverySeed{}
		}
		c.Overlap = len(c.Seeds)
		c.Lanes = []string{c.Lane}
		out = append(out, c)
	}
	return out, rows.Err()
}

// DiscoveryLanesRefreshedAt is when one collection's looked-up lanes were last
// refreshed, zero when never.
func DiscoveryLanesRefreshedAt(userID, collection string) (time.Time, error) {
	var at time.Time
	err := DB.QueryRow(`SELECT refreshed_at FROM discovery_lane_refresh WHERE user_id = $1 AND collection = $2`,
		userID, collection).Scan(&at)
	if err == sql.ErrNoRows {
		return time.Time{}, nil
	}
	return at, err
}

// MarkDiscoveryLanesRefreshed stamps one collection's lanes as refreshed now.
func MarkDiscoveryLanesRefreshed(userID, collection string) error {
	_, err := DB.Exec(`
		INSERT INTO discovery_lane_refresh (user_id, collection, refreshed_at) VALUES ($1, $2, NOW())
		ON CONFLICT (user_id, collection) DO UPDATE SET refreshed_at = NOW()`, userID, collection)
	return err
}

// CollectionPaper is one of a collection's papers, as the lane lookups need
// it: what it is, and how to find it upstream.
type CollectionPaper struct {
	ID      string
	Title   string
	DOI     string
	Authors string
}

// ListCollectionPapers returns the papers in one collection subtree over the
// same document set discovery uses, most recently added first.
func ListCollectionPapers(userID, collection string) ([]CollectionPaper, error) {
	rows, err := DB.Query(`
		SELECT d.id::text, COALESCE(d.description, ''), LOWER(COALESCE(d.doi, '')), COALESCE(d.authors, '')
		FROM documents d
		WHERE `+accessibleDocsPredicate+` AND `+scopedCollectionPredicate+`
		ORDER BY d.created_at DESC
	`, userID, collection)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CollectionPaper
	for rows.Next() {
		var p CollectionPaper
		if err := rows.Scan(&p.ID, &p.Title, &p.DOI, &p.Authors); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// CollectionReference is one reference DOI the collection's papers cite,
// with the papers citing it.
type CollectionReference struct {
	DOI   string
	Seeds []DiscoverySeed
}

// ListCollectionReferences returns the DOIs the collection's papers cite, most
// widely cited within the collection first, at most limit.
func ListCollectionReferences(userID, collection string, limit int) ([]CollectionReference, error) {
	rows, err := DB.Query(`
		SELECT LOWER(c.reference_doi),
		       jsonb_agg(DISTINCT jsonb_build_object('doc_id', d.id::text, 'title', d.description))
		FROM document_citations c
		JOIN documents d ON d.id = c.document_id
		WHERE `+accessibleDocsPredicate+` AND `+scopedCollectionPredicate+`
		  AND COALESCE(c.reference_doi, '') <> ''
		GROUP BY LOWER(c.reference_doi)
		ORDER BY COUNT(DISTINCT d.id) DESC, LOWER(c.reference_doi)
		LIMIT $3
	`, userID, collection, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CollectionReference
	for rows.Next() {
		var r CollectionReference
		var seeds []byte
		if err := rows.Scan(&r.DOI, &seeds); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(seeds, &r.Seeds); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ── Followed authors ─────────────────────────────────────────────────────────

// FollowedAuthor is one author a reader follows.
type FollowedAuthor struct {
	AuthorID    string     `json:"author_id"`
	Name        string     `json:"name"`
	Affiliation string     `json:"affiliation,omitempty"`
	Collection  *string    `json:"collection"`
	CreatedAt   time.Time  `json:"created_at"`
	CheckedAt   *time.Time `json:"checked_at,omitempty"`
}

// FollowAuthor starts (or refreshes the details of) following an author.
// collection is where the follow was made from, nil when unscoped.
func FollowAuthor(userID, authorID, name, affiliation string, collection *string) error {
	_, err := DB.Exec(`
		INSERT INTO followed_authors (user_id, author_id, name, affiliation, collection)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (user_id, author_id) DO UPDATE
		SET name        = CASE WHEN EXCLUDED.name <> '' THEN EXCLUDED.name ELSE followed_authors.name END,
		    affiliation = CASE WHEN EXCLUDED.affiliation <> '' THEN EXCLUDED.affiliation ELSE followed_authors.affiliation END,
		    collection  = EXCLUDED.collection
	`, userID, authorID, name, affiliation, collection)
	return err
}

// ErrFollowLimit means the reader already follows as many authors as allowed.
var ErrFollowLimit = errors.New("too many followed authors")

// FollowAuthorUpTo is FollowAuthor for a reader who may follow at most max
// authors: a new follow past that is refused with ErrFollowLimit, while one
// already followed is refreshed as before. The count and the insert run
// under a lock on the reader, so requests sent together cannot each find
// room for one more.
func FollowAuthorUpTo(userID, authorID, name, affiliation string, collection *string, max int) error {
	tx, err := DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	if _, err := tx.Exec(`SELECT pg_advisory_xact_lock(hashtext('followed_authors:' || $1))`, userID); err != nil {
		return err
	}
	var followed bool
	var n int
	if err := tx.QueryRow(`
		SELECT COALESCE(bool_or(author_id = $2), false), COUNT(*)
		FROM followed_authors WHERE user_id = $1`, userID, authorID).Scan(&followed, &n); err != nil {
		return err
	}
	if !followed && n >= max {
		return ErrFollowLimit
	}
	if _, err := tx.Exec(`
		INSERT INTO followed_authors (user_id, author_id, name, affiliation, collection)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (user_id, author_id) DO UPDATE
		SET name        = CASE WHEN EXCLUDED.name <> '' THEN EXCLUDED.name ELSE followed_authors.name END,
		    affiliation = CASE WHEN EXCLUDED.affiliation <> '' THEN EXCLUDED.affiliation ELSE followed_authors.affiliation END,
		    collection  = EXCLUDED.collection
	`, userID, authorID, name, affiliation, collection); err != nil {
		return err
	}
	return tx.Commit()
}

// UnfollowAuthor stops following an author, reporting whether they were
// followed. Their cached works go with the follow.
func UnfollowAuthor(userID, authorID string) (bool, error) {
	res, err := DB.Exec(`DELETE FROM followed_authors WHERE user_id = $1 AND author_id = $2`, userID, authorID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// ListFollowedAuthors returns everyone the reader follows, by name.
func ListFollowedAuthors(userID string) ([]FollowedAuthor, error) {
	rows, err := DB.Query(`
		SELECT author_id, name, affiliation, collection, created_at, checked_at
		FROM followed_authors WHERE user_id = $1 ORDER BY LOWER(name), author_id
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []FollowedAuthor{}
	for rows.Next() {
		var a FollowedAuthor
		var col sql.NullString
		var checked sql.NullTime
		if err := rows.Scan(&a.AuthorID, &a.Name, &a.Affiliation, &col, &a.CreatedAt, &checked); err != nil {
			return nil, err
		}
		if col.Valid {
			c := col.String
			a.Collection = &c
		}
		if checked.Valid {
			t := checked.Time
			a.CheckedAt = &t
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// ListUsersWithDueFollows returns readers who follow at least one author not
// checked within interval, among the accounts discovery currently serves.
func ListUsersWithDueFollows(interval time.Duration, limit int) ([]string, error) {
	rows, err := DB.Query(`
		SELECT f.user_id FROM followed_authors f
		JOIN users u ON u.user_id = f.user_id
		WHERE (f.checked_at IS NULL OR f.checked_at < NOW() - make_interval(secs => $1))
		  AND `+discoveryActiveUser+`
		GROUP BY f.user_id
		ORDER BY MIN(COALESCE(f.checked_at, 'epoch'::timestamptz))
		LIMIT $2
	`, interval.Seconds(), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var u string
		if err := rows.Scan(&u); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// AuthorWork is one recent work by a followed author, for storage and for the
// author lane.
type AuthorWork struct {
	AuthorID  string `json:"author_id"`
	DOI       string `json:"doi"`
	Title     string `json:"title"`
	Authors   string `json:"authors"`
	PubYear   string `json:"pub_year"`
	PubDate   string `json:"pub_date"`
	Venue     string `json:"venue"`
	VenueType string `json:"venue_type"`
	// CitedBy is -1 when unknown.
	CitedBy     int       `json:"cited_by"`
	FirstSeenAt time.Time `json:"first_seen_at"`
}

// StoreFollowedAuthorWorks records the works one lookup found for the given
// authors and stamps each author checked. It returns the works that were not
// stored before: the ones worth telling the reader about. An author's works
// the lookup no longer returns are kept: they aged out of the lookup window,
// they were not withdrawn.
func StoreFollowedAuthorWorks(userID string, authorIDs []string, works []AuthorWork) ([]AuthorWork, error) {
	tx, err := DB.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() //nolint:errcheck

	var fresh []AuthorWork
	for _, w := range works {
		doi := strings.ToLower(strings.TrimSpace(w.DOI))
		if doi == "" || w.AuthorID == "" {
			continue
		}
		var cited sql.NullInt64
		if w.CitedBy >= 0 {
			cited = sql.NullInt64{Int64: int64(w.CitedBy), Valid: true}
		}
		var inserted bool
		err := tx.QueryRow(`
			INSERT INTO followed_author_works (user_id, author_id, doi, title, authors, pub_year, pub_date,
			                                   venue, venue_type, cited_by)
			SELECT $1, $2, $3, $4, $5, $6, $7, $8, $9, $10
			WHERE EXISTS (SELECT 1 FROM followed_authors WHERE user_id = $1 AND author_id = $2)
			ON CONFLICT (user_id, author_id, doi) DO UPDATE
			SET title = EXCLUDED.title, authors = EXCLUDED.authors, pub_year = EXCLUDED.pub_year,
			    pub_date = EXCLUDED.pub_date, venue = EXCLUDED.venue, venue_type = EXCLUDED.venue_type,
			    cited_by = COALESCE(EXCLUDED.cited_by, followed_author_works.cited_by)
			RETURNING (xmax = 0)
		`, userID, w.AuthorID, doi, w.Title, w.Authors, w.PubYear, w.PubDate, w.Venue, w.VenueType, cited).Scan(&inserted)
		if err == sql.ErrNoRows {
			continue // unfollowed while the lookup ran
		}
		if err != nil {
			return nil, err
		}
		if inserted {
			w.DOI = doi
			fresh = append(fresh, w)
		}
	}
	if _, err := tx.Exec(`UPDATE followed_authors SET checked_at = NOW() WHERE user_id = $1 AND author_id = ANY($2)`,
		userID, pq.Array(authorIDs)); err != nil {
		return nil, err
	}
	return fresh, tx.Commit()
}

// FollowedAuthorWork is a stored work together with who wrote it, as the
// author lane and the followed-authors page read it.
type FollowedAuthorWork struct {
	AuthorWork
	AuthorName       string  `json:"author_name"`
	FollowCollection *string `json:"follow_collection"`
}

// ListFollowedAuthorWorks returns the stored works of everyone the reader
// follows that are not in their library, newest first, at most limit.
func ListFollowedAuthorWorks(userID string, limit int) ([]FollowedAuthorWork, error) {
	rows, err := DB.Query(`
		WITH owned AS (
			SELECT DISTINCT LOWER(d.doi) AS doi FROM documents d
			WHERE d.doi <> '' AND `+accessibleDocsPredicate+`
		)
		SELECT w.author_id, w.doi, w.title, w.authors, w.pub_year, w.pub_date, w.venue, w.venue_type,
		       COALESCE(w.cited_by, -1), w.first_seen_at, a.name, a.collection
		FROM followed_author_works w
		JOIN followed_authors a ON a.user_id = w.user_id AND a.author_id = w.author_id
		WHERE w.user_id = $1 AND w.doi NOT IN (SELECT doi FROM owned)
		ORDER BY NULLIF(w.pub_date, '') DESC NULLS LAST, w.pub_year DESC, w.doi
		LIMIT $2
	`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []FollowedAuthorWork
	for rows.Next() {
		var w FollowedAuthorWork
		var col sql.NullString
		if err := rows.Scan(&w.AuthorID, &w.DOI, &w.Title, &w.Authors, &w.PubYear, &w.PubDate, &w.Venue,
			&w.VenueType, &w.CitedBy, &w.FirstSeenAt, &w.AuthorName, &col); err != nil {
			return nil, err
		}
		if col.Valid {
			c := col.String
			w.FollowCollection = &c
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

// GetDiscoveryLaneCounts returns, per collection path, how many papers the
// lanes beyond "cites" offer it: missing foundations, looked-up lane rows and
// topic-watch matches, minus what the reader owns or has answered for there.
// The picker adds it to a collection's citing-paper count, so a collection
// whose papers nobody has cited yet but whose references point somewhere is
// not shown as empty.
//
// A paper in two lanes, or in a lane and the citing set, can be counted
// twice; the number says roughly how much is waiting, and the feed itself
// shows each paper once.
func GetDiscoveryLaneCounts(userID string) (map[string]int, error) {
	rows, err := DB.Query(`
		WITH accessible AS (
			-- One row per (paper, collection it is filed under).
			SELECT d.id, p.path AS collection
			FROM documents d
			CROSS JOIN LATERAL `+docCollectionPaths+` AS p(path)
			WHERE `+accessibleDocsPredicate+`
		),
		scopes AS (
			SELECT ''::text AS collection
			WHERE EXISTS (SELECT 1 FROM accessible WHERE collection = '')
			UNION
			SELECT DISTINCT array_to_string((string_to_array(p.collection, '/'))[1:part.n], '/')
			FROM (SELECT DISTINCT collection FROM accessible WHERE collection <> '') p
			CROSS JOIN LATERAL generate_series(1, array_length(string_to_array(p.collection, '/'), 1)) AS part(n)
		),
		owned AS (
			SELECT DISTINCT LOWER(d.doi) AS doi FROM documents d
			WHERE d.doi <> '' AND `+accessibleDocsPredicate+`
		),
		handled AS (
			SELECT collection, doi FROM discovery_feedback WHERE user_id = $1
		),
		foundations AS (
			SELECT s.collection, LOWER(c.reference_doi) AS doi
			FROM scopes s
			JOIN accessible a
			  ON (s.collection = '' AND a.collection = '')
			  OR (s.collection <> '' AND (a.collection = s.collection
			      OR left(a.collection, length(s.collection) + 1) = s.collection || '/'))
			JOIN document_citations c ON c.document_id = a.id
			WHERE COALESCE(c.reference_doi, '') <> ''
			  AND LOWER(c.reference_doi) NOT IN (SELECT doi FROM owned)
			  AND (c.matched_doc_id IS NULL OR c.matched_doc_id NOT IN (SELECT id FROM accessible))
			  AND NOT EXISTS (SELECT 1 FROM handled h WHERE h.collection = s.collection AND h.doi = LOWER(c.reference_doi))
			GROUP BY s.collection, LOWER(c.reference_doi)
			HAVING COUNT(DISTINCT a.id) >= $2
		),
		lane AS (
			SELECT li.collection, li.doi FROM discovery_lane_items li
			WHERE li.user_id = $1
			  AND li.doi NOT IN (SELECT doi FROM owned)
			  AND NOT EXISTS (SELECT 1 FROM handled h WHERE h.collection = li.collection AND h.doi = li.doi)
			UNION ALL
			SELECT w.collection, wi.doi FROM discovery_watch_items wi
			JOIN discovery_watches w ON w.id = wi.watch_id
			WHERE w.user_id = $1 AND NOT w.paused
			  AND wi.doi NOT IN (SELECT doi FROM owned)
			  AND NOT EXISTS (SELECT 1 FROM handled h WHERE h.collection = w.collection AND h.doi = wi.doi)
		)
		SELECT collection, COUNT(DISTINCT doi) FROM (
			SELECT * FROM foundations UNION ALL SELECT * FROM lane
		) x GROUP BY collection
	`, userID, FoundationMinCiters)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var c string
		var n int
		if err := rows.Scan(&c, &n); err != nil {
			return nil, err
		}
		out[c] = n
	}
	return out, rows.Err()
}
