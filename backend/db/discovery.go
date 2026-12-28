package db

import (
	"database/sql"
	"encoding/json"
	"time"
)

// ── Paper discovery ─────────────────────────────────────────────────────────
//
// Discovery surfaces papers that cite the user's library but are not in it yet.
// The raw material is the citing_papers cache (OpenCitations, with an OpenAlex
// fallback); this file turns it into candidates the discovery ranker can score.
//
// Everything here is scoped to ONE collection subtree. A collection is a
// thematic segment of a library — a reading list on one subject — so a paper
// citing the robotics collection is a robotics recommendation and has no
// business being weighed, counted, or explained against the vision collection
// sitting next to it. A parent collection includes the papers filed in its
// descendants, matching the library's collection views. Every query below
// therefore takes a collection and answers only for its subtree.
//
// These rules govern which documents count as "the user's library" here, and
// they must match what the library list itself shows, or a collection can hold cited
// papers and still never appear under discovery:
//
//   - documents the user uploaded (user_id), and
//   - documents in a collection the user owns — a collaborator's uploads into
//     the user's own shared collection, and
//   - documents in a collection the user has joined as a member.
//
// accessibleDocsPredicate is that rule, kept in one place so every discovery
// query uses the same set. $1 is the user id. Trashed documents are never
// accessible: a paper in the trash must not seed a discovery, appear in a
// citation graph, or count towards a collection.
//
// Every use is AND-ed into a WHERE clause, so the trailing conjunct is safe to
// append here rather than being repeated at each call site.
const accessibleDocsPredicate = `(
	d.user_id = $1
	OR EXISTS (SELECT 1 FROM document_collections dc JOIN collections c ON c.id = dc.collection_id
	           WHERE dc.document_id = d.id AND c.owner_id = $1)
    OR EXISTS (SELECT 1 FROM document_collections dc WHERE dc.document_id = d.id AND dc.collection_id IN ` + memberCollectionIDs + `)
) AND d.deleted_at IS NULL
AND NOT EXISTS (
	SELECT 1 FROM document_collections dc
	JOIN collections archived_collection ON archived_collection.id = dc.collection_id
	WHERE dc.document_id = d.id AND archived_collection.archived_at IS NOT NULL
)`

// docPathDepthSQL is MaxCollectionDepth spelled for the SQL below, which has
// to be a constant (a test keeps the two equal).
const docPathDepthSQL = "8"

// docCollectionPaths lists, as a subquery over the outer document d, every
// collection path d is filed under: each collection it is a member of
// (document_collections, the authoritative set), as its full path. A paper
// with no membership row has its legacy documents.collection instead, which
// is "" for a paper in no collection at all: the unfiled bucket. So every
// document has at least one path, and "" only when it is filed nowhere.
//
// Discovery used to read documents.collection alone, the paper's first
// collection, so a collection holding papers only filed there second had no
// feed, counts or map. A paper in two collections now belongs to both.
const docCollectionPaths = `(
	WITH RECURSIVE up AS (
		SELECT dcp.collection_id AS seed, c.name::text AS name, c.parent_id, 1 AS depth
		FROM document_collections dcp
		JOIN collections c ON c.id = dcp.collection_id
		WHERE dcp.document_id = d.id
		UNION ALL
		SELECT up.seed, c.name::text, c.parent_id, up.depth + 1
		FROM collections c JOIN up ON c.id = up.parent_id
		WHERE up.depth < ` + docPathDepthSQL + `
	)
	SELECT string_agg(up.name, '` + CollectionPathSeparator + `' ORDER BY up.depth DESC) AS path
	FROM up GROUP BY up.seed
	UNION
	SELECT COALESCE(d.collection, '')
	WHERE NOT EXISTS (SELECT 1 FROM document_collections dcx WHERE dcx.document_id = d.id)
)`

// DiscoverySeed is one library document a discovered paper cites — the reason
// the paper surfaced. Both seeds and the papers they surface belong to the one
// collection the query was scoped to, so a seed carries no collection of its
// own.
type DiscoverySeed struct {
	DocID string `json:"doc_id"`
	Title string `json:"title"`
	// Citations is the library paper's own global citation count, nil when
	// it has never been looked up. Citing a paper half the field cites says
	// less about a candidate than citing a niche one (discovery.seedWeight).
	Citations *int `json:"citations,omitempty"`
}

// DiscoveryCandidate is one paper that cites a collection, together with the
// raw signals the ranker scores. It is deliberately free of any score: the
// discovery package owns ranking, this package owns retrieval.
type DiscoveryCandidate struct {
	DOI     string `json:"doi"`
	Title   string `json:"title"`
	Authors string `json:"authors"`
	PubYear string `json:"pub_year"`
	Venue   string `json:"venue"`

	// CitedBy is the candidate's own global citation count, -1 when it has
	// not been looked up yet. It measures standing in the field at large,
	// which is a different question from Overlap (standing in this
	// collection), so the two are scored separately.
	CitedBy int `json:"cited_by"`
	// VenueType is the OpenAlex source type of the candidate's venue
	// ("journal", "conference", "repository", ...), "" when unknown.
	VenueType string `json:"venue_type"`

	// Seeds are the collection's documents this paper cites, deduplicated.
	Seeds []DiscoverySeed `json:"seeds"`
	// Overlap is len(Seeds): how many of the collection's papers this one
	// builds on.
	Overlap int `json:"overlap"`

	// SeedReadLater is true when at least one seed is flagged read-later.
	SeedReadLater bool `json:"seed_read_later"`
	// SeedOpened is true when at least one seed has been read in the app.
	SeedOpened bool `json:"seed_opened"`
	// NewestSeedAt is when the most recently added seed joined the collection —
	// a proxy for "this is what the user is working on right now".
	NewestSeedAt time.Time `json:"newest_seed_at"`
	// FirstSeenAt is when discovery first learnt of this paper for this
	// collection, which "new since your last visit" compares against.
	FirstSeenAt time.Time `json:"first_seen_at"`

	// Lane is the source that brought this paper into the feed (LaneCites,
	// LaneFoundation, ...). A paper several sources found carries the
	// strongest as Lane and all of them in Lanes.
	Lane  string   `json:"lane"`
	Lanes []string `json:"lanes"`
	// Strength is the lane's own measure of the tie: for LaneCoupling the
	// number of references shared with the collection; otherwise the number
	// of the collection's papers it is tied to, which is Overlap.
	Strength int `json:"strength"`
	// Authors followed by the reader who wrote it (LaneAuthor only).
	FollowedAuthors []string `json:"followed_authors,omitempty"`
	// Watches are the queries of the reader's topic watches it matched
	// (LaneWatch only).
	Watches []string `json:"watches,omitempty"`
}

// The discovery lanes: the sources a feed row can come from. See migration
// 000104 for what each one means.
const (
	LaneCites      = "cites"
	LaneFoundation = "foundation"
	LaneCoupling   = "coupling"
	LaneRelated    = "related"
	LaneAuthor     = "author"
	LaneWatch      = "watch"
)

// scopedCollectionPredicate restricts documents d to the collection subtree
// named by $2, as every discovery query does: d is in it when any of its
// collections is $2 or nested in it. "" is the unfiled bucket, the papers in
// no collection at all (see docCollectionPaths).
const scopedCollectionPredicate = `EXISTS (
	SELECT 1 FROM ` + docCollectionPaths + ` AS scope_path(path)
	WHERE ($2 = '' AND scope_path.path = '')
	   OR ($2 <> '' AND (
	       scope_path.path = $2
	       OR left(scope_path.path, length($2) + 1) = $2 || '/'
	   ))
)`

// DiscoveryQueryOptions bounds a candidate query.
type DiscoveryQueryOptions struct {
	// MinOverlap is the least number of the collection's papers a candidate
	// must cite. 1 is the meaningful default: requiring 2 silently erases every
	// collection whose papers are only ever cited one at a time.
	MinOverlap int
	// Limit caps the result set, so a heavily-cited collection cannot pull its
	// entire citation graph into memory.
	Limit int
}

func (o DiscoveryQueryOptions) withDefaults() DiscoveryQueryOptions {
	if o.MinOverlap < 1 {
		o.MinOverlap = 1
	}
	if o.Limit <= 0 {
		o.Limit = 2000
	}
	return o
}

// discoveryCandidateQuery aggregates the citing-paper cache for one collection
// into one row per citing DOI.
//
// Details that matter:
//
//   - `scoped` is the collection, `owned` is the whole library. A paper the
//     user already has filed under some other collection is something they
//     own, not a discovery. Leaving it out is the one place where knowing
//     about other collections helps.
//   - `handled` is what the reader has already decided about, in *this*
//     collection: hidden as not worth their time, or sent to the library and
//     still in the ingest queue. Either way the paper has had its answer, and
//     a feed that asked again on the next visit would be the reason the same
//     rows sat at the top of it forever.
//   - Citing DOIs are grouped case-insensitively. They are stored as upstream
//     returned them, so the same paper can otherwise appear twice.
//   - Seeds are aggregated as JSON objects, not as parallel string_agg lists.
//     Parallel lists drift apart the moment two documents share a title (the
//     DISTINCT collapses one side but not the other), which silently mislabels
//     which papers a discovery builds on. A parent collection's seeds include
//     papers filed in any descendant collection.
const discoveryCandidateQuery = `
WITH scoped AS (
	SELECT d.id, d.description, d.read_later, d.read_pages_max, d.created_at, d.citation_count
	FROM documents d
	WHERE ` + accessibleDocsPredicate + `
	  AND ` + scopedCollectionPredicate + `
),
owned AS (
	SELECT DISTINCT LOWER(d.doi) AS doi
	FROM documents d
	WHERE d.doi <> '' AND ` + accessibleDocsPredicate + `
),
handled AS (
	SELECT doi FROM discovery_feedback WHERE user_id = $1 AND collection = $2
),
pairs AS (
	SELECT LOWER(cp.citing_doi) AS doi_key,
	       cp.citing_doi         AS doi_raw,
	       s.id                  AS doc_id,
	       s.description         AS doc_title,
	       s.citation_count      AS doc_citations,
	       NULLIF(cp.title, '')    AS title,
	       NULLIF(cp.authors, '')  AS authors,
	       NULLIF(cp.pub_year, '') AS pub_year,
	       NULLIF(cp.venue, '')    AS venue,
	       cp.cited_by_count       AS cited_by,
	       NULLIF(cp.venue_type, '') AS venue_type,
	       s.read_later, s.read_pages_max, s.created_at,
	       cp.first_seen_at
	FROM citing_papers cp
	JOIN scoped s ON s.id = cp.document_id
	WHERE cp.citing_doi <> ''
	  AND LOWER(cp.citing_doi) NOT IN (SELECT doi FROM owned)
	  AND LOWER(cp.citing_doi) NOT IN (SELECT doi FROM handled)
)
SELECT p.doi_raw_min,
       COALESCE(p.title, ''),
       COALESCE(p.authors, ''),
       COALESCE(p.pub_year, ''),
       COALESCE(p.venue, ''),
       COALESCE(p.cited_by, -1),
       COALESCE(p.venue_type, ''),
       p.overlap,
       p.seed_read_later,
       p.seed_opened,
       p.newest_seed_at,
       p.seeds,
       p.first_seen_at
FROM (
	SELECT doi_key,
	       MIN(doi_raw)   AS doi_raw_min,
	       MAX(title)     AS title,
	       MAX(authors)   AS authors,
	       MAX(pub_year)  AS pub_year,
	       MAX(venue)     AS venue,
	       MAX(cited_by)  AS cited_by,
	       MAX(venue_type) AS venue_type,
	       COUNT(DISTINCT doc_id)       AS overlap,
	       BOOL_OR(read_later)          AS seed_read_later,
	       BOOL_OR(read_pages_max > 0)  AS seed_opened,
	       MAX(created_at)              AS newest_seed_at,
	       MIN(first_seen_at)           AS first_seen_at,
	       jsonb_agg(DISTINCT jsonb_build_object(
	           'doc_id', doc_id::text,
	           'title', doc_title,
	           'citations', doc_citations)) AS seeds
	FROM pairs
	GROUP BY doi_key
) p
WHERE p.overlap >= $3
ORDER BY p.overlap DESC, p.pub_year DESC NULLS LAST, p.doi_key
LIMIT $4
`

// GetDiscoveryCandidates returns the papers that cite the given collection
// subtree but are not anywhere in the user's library, one row per citing DOI,
// with the collection's papers each one builds on attached.
func GetDiscoveryCandidates(userID, collection string, opts DiscoveryQueryOptions) ([]DiscoveryCandidate, error) {
	opts = opts.withDefaults()

	rows, err := DB.Query(discoveryCandidateQuery, userID, collection, opts.MinOverlap, opts.Limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []DiscoveryCandidate
	for rows.Next() {
		var c DiscoveryCandidate
		var newestSeed, firstSeen sql.NullTime
		var seedsJSON []byte
		if err := rows.Scan(&c.DOI, &c.Title, &c.Authors, &c.PubYear, &c.Venue,
			&c.CitedBy, &c.VenueType,
			&c.Overlap, &c.SeedReadLater, &c.SeedOpened,
			&newestSeed, &seedsJSON, &firstSeen); err != nil {
			return nil, err
		}
		if firstSeen.Valid {
			c.FirstSeenAt = firstSeen.Time
		}
		if newestSeed.Valid {
			c.NewestSeedAt = newestSeed.Time
		}
		if len(seedsJSON) > 0 {
			if err := json.Unmarshal(seedsJSON, &c.Seeds); err != nil {
				return nil, err
			}
		}
		if c.Seeds == nil {
			c.Seeds = []DiscoverySeed{}
		}
		c.Lane, c.Lanes, c.Strength = LaneCites, []string{LaneCites}, c.Overlap
		out = append(out, c)
	}
	return out, rows.Err()
}

// DiscoveryCollection is one collection as the picker shows it: how much of it
// discovery can see, and how much it has found. Reporting all three counts is
// what lets the picker tell "this collection has nothing new" apart from "this
// collection has not been looked up yet".
type DiscoveryCollection struct {
	Name string `json:"name"`
	// Documents is the number of accessible documents in the collection.
	Documents int `json:"documents"`
	// WithCitations is how many of them have at least one cached citing paper.
	WithCitations int `json:"with_citations"`
	// Candidates is how many distinct papers cite the collection without
	// already being in the library.
	Candidates int `json:"candidates"`
	// UpdatedAt is when the collection last gained a document, so the picker
	// can lead with what the user is actually working on.
	UpdatedAt time.Time `json:"updated_at"`
}

// GetDiscoveryCollections returns one row per collection over the user's
// accessible documents. Parent rows are synthesized from descendant papers
// when necessary, so a parent with no directly filed papers still appears with
// the complete subtree count. It also includes collections that currently yield
// nothing and the unfiled bucket. It is the entire payload the discovery picker
// needs.
//
// Collections the reader took out of discovery are left out, which is what
// keeps them from being ranked, digested or picked from.
func GetDiscoveryCollections(userID string) ([]DiscoveryCollection, error) {
	shown, _, err := SplitDiscoveryCollections(userID)
	return shown, err
}

// SplitDiscoveryCollections is GetDiscoveryCollections with the collections the
// reader took out of discovery returned beside the rest.
func SplitDiscoveryCollections(userID string) (shown, excluded []DiscoveryCollection, err error) {
	exclusions, err := GetDiscoveryExclusions(userID)
	if err != nil {
		return nil, nil, err
	}
	cols, err := discoveryCollections(userID, nil)
	if err != nil {
		return nil, nil, err
	}
	for _, c := range cols {
		if exclusions.Covers(c.Name) {
			excluded = append(excluded, c)
		} else {
			shown = append(shown, c)
		}
	}
	return shown, excluded, nil
}

// GetDiscoveryCollection returns one collection's counts, or nil when the user
// has no document in a collection by that name. Both "no such collection" and
// "someone else's collection" answer nil, so a feed request can never confirm
// that another user's collection exists.
//
// It exists so opening one feed does not have to aggregate the citation graph
// of every other collection just to title a page. A collection taken out of
// discovery is still returned: it exists, and a topic watch may be kept for it.
func GetDiscoveryCollection(userID, name string) (*DiscoveryCollection, error) {
	cols, err := discoveryCollections(userID, &name)
	if err != nil || len(cols) == 0 {
		return nil, err
	}
	return &cols[0], nil
}

// discoveryCollections is the shared body of both. `only` narrows it to a
// single collection; nil lists them all. `scopes` contains every path prefix of
// an accessible document path, which gives parents the same subtree semantics
// as candidate retrieval without exposing empty collections the user cannot
// reach through a paper.
//
// Note which counts the exclusions apply to. `with_citations` asks whether a
// document has been looked up at all, so it counts every cached citer,
// including the ones that can never reach a feed. `candidates` asks what is
// waiting to be read, so it counts only the citers that can: not already in
// the library, not already handled here. Collapsing the two would make a
// collection whose every citer the reader owned or hid report as "citation
// data hasn't arrived yet".
func discoveryCollections(userID string, only *string) ([]DiscoveryCollection, error) {
	rows, err := DB.Query(`
		WITH accessible AS (
			-- One row per (paper, collection it is filed under).
			SELECT d.id, p.path AS collection, d.created_at
			FROM documents d
			CROSS JOIN LATERAL `+docCollectionPaths+` AS p(path)
			WHERE `+accessibleDocsPredicate+`
		),
		named_paths AS (
			SELECT DISTINCT collection
			FROM accessible
			WHERE collection <> ''
		),
		scopes AS (
			SELECT ''::text AS collection
			WHERE EXISTS (SELECT 1 FROM accessible WHERE collection = '')
			UNION
			SELECT DISTINCT array_to_string(
				(string_to_array(p.collection, '/'))[1:part.n], '/') AS collection
			FROM named_paths p
			CROSS JOIN LATERAL generate_series(
				1, array_length(string_to_array(p.collection, '/'), 1)
			) AS part(n)
		),
		owned AS (
			SELECT DISTINCT LOWER(d.doi) AS doi
			FROM documents d
			WHERE d.doi <> '' AND `+accessibleDocsPredicate+`
		),
		handled AS (
			SELECT collection, doi FROM discovery_feedback WHERE user_id = $1
		)
		SELECT s.collection,
		       COUNT(DISTINCT a.id) AS documents,
		       COUNT(DISTINCT a.id) FILTER (WHERE cp.citing_doi IS NOT NULL) AS with_citations,
		       COUNT(DISTINCT LOWER(cp.citing_doi)) FILTER (
		           -- A citer the user already owns, or has already answered
		           -- for in this collection, can never reach the feed, so
		           -- counting it here would make the picker promise rows
		           -- discovery was never going to show.
		           WHERE LOWER(cp.citing_doi) NOT IN (SELECT doi FROM owned)
		           AND NOT EXISTS (
		                 SELECT 1 FROM handled h
		                 WHERE h.collection = s.collection
		                   AND h.doi = LOWER(cp.citing_doi))
		       ) AS candidates,
		       MAX(a.created_at) AS updated_at
		FROM scopes s
		LEFT JOIN accessible a
		       ON a.collection = s.collection
		       OR left(a.collection, length(s.collection) + 1) = s.collection || '/'
		LEFT JOIN citing_papers cp
		       ON cp.document_id = a.id
		      AND cp.citing_doi <> ''
		WHERE ($2::text IS NULL OR s.collection = $2)
		GROUP BY s.collection
		ORDER BY s.collection
	`, userID, only)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []DiscoveryCollection
	for rows.Next() {
		var c DiscoveryCollection
		var updated sql.NullTime
		if err := rows.Scan(&c.Name, &c.Documents, &c.WithCitations, &c.Candidates, &updated); err != nil {
			return nil, err
		}
		if updated.Valid {
			c.UpdatedAt = updated.Time
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// CollectionDocument is one of a collection's papers, reduced to what the
// ranking prompt is built from.
type CollectionDocument struct {
	Title     string
	Citations int
	Venue     string
	Abstract  string
}

// ListCollectionDocuments returns the papers in one collection subtree, newest
// first, over the same document set discovery itself uses, so a collection the
// user has only joined is described by its papers rather than by the user's
// own (empty) uploads.
func ListCollectionDocuments(userID, collection string) ([]CollectionDocument, error) {
	rows, err := DB.Query(`
		SELECT COALESCE(d.description, ''), COALESCE(d.citation_count, 0), COALESCE(d.venue, ''),
		       COALESCE(d.abstract, '')
		FROM documents d
		WHERE `+accessibleDocsPredicate+`
		  AND `+scopedCollectionPredicate+`
		ORDER BY d.created_at DESC
	`, userID, collection)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []CollectionDocument
	for rows.Next() {
		var d CollectionDocument
		if err := rows.Scan(&d.Title, &d.Citations, &d.Venue, &d.Abstract); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// ── What the reader has already decided ─────────────────────────────────────

// DiscoveryVerdict is a reader's answer to one recommendation.
type DiscoveryVerdict string

const (
	// DiscoveryHidden is "not worth my time": the paper leaves this
	// collection's feed and does not come back.
	DiscoveryHidden DiscoveryVerdict = "hidden"
	// DiscoverySaved is "send it to my library": the paper leaves the feed
	// immediately rather than sitting in it for the minutes the import takes,
	// only to vanish once it lands.
	DiscoverySaved DiscoveryVerdict = "saved"
)

// ValidDiscoveryVerdict reports whether v is one of the two answers a feed can
// record, so a handler can reject anything else before it reaches the table's
// own constraint.
func ValidDiscoveryVerdict(v DiscoveryVerdict) bool {
	return v == DiscoveryHidden || v == DiscoverySaved
}

// DiscoveryFeedback is one recorded verdict, as the "already handled" list
// shows it back.
type DiscoveryFeedback struct {
	DOI   string           `json:"doi"`
	Title string           `json:"title"`
	State DiscoveryVerdict `json:"state"`
	At    time.Time        `json:"at"`
}

// SetDiscoveryFeedback records (or changes) the reader's verdict on one paper
// in one collection. The title is kept so the paper can still be named in the
// handled list after it has left the candidate set; a later call that has no
// title does not erase the one already stored.
//
// The paper's authors and venue are copied from what discovery knows about it
// (discoveryPaperMetaSQL), so the verdict can inform the next ranking of this
// collection — see GetDiscoveryFeedbackSignals.
func SetDiscoveryFeedback(userID, collection, doi, title string, state DiscoveryVerdict) error {
	_, err := DB.Exec(`
		WITH meta AS (`+discoveryPaperMetaSQL+`)
		INSERT INTO discovery_feedback (user_id, collection, doi, state, title, authors, venue)
		SELECT $1, $2, LOWER($3), $4, $5,
		       COALESCE((SELECT authors FROM meta), ''),
		       COALESCE((SELECT venue FROM meta), '')
		ON CONFLICT (user_id, collection, doi) DO UPDATE
		SET state      = EXCLUDED.state,
		    title      = CASE WHEN EXCLUDED.title <> '' THEN EXCLUDED.title
		                      ELSE discovery_feedback.title END,
		    authors    = CASE WHEN EXCLUDED.authors <> '' THEN EXCLUDED.authors
		                      ELSE discovery_feedback.authors END,
		    venue      = CASE WHEN EXCLUDED.venue <> '' THEN EXCLUDED.venue
		                      ELSE discovery_feedback.venue END,
		    created_at = NOW()
	`, userID, collection, doi, string(state), title)
	return err
}

// discoveryPaperMetaSQL selects one row of (authors, venue) for the paper
// whose DOI is $3, from whatever discovery has on it: the citer cache, the
// looked-up lanes, followed authors' works, topic-watch matches, or the
// collection's own reference lists. Public bibliographic data, so it is not
// scoped to the reader.
const discoveryPaperMetaSQL = `
	SELECT authors, venue FROM (
		SELECT COALESCE(authors, '') AS authors, COALESCE(venue, '') AS venue, 0 AS pref
		FROM citing_papers WHERE LOWER(citing_doi) = LOWER($3)
		UNION ALL
		SELECT authors, venue, 1 FROM discovery_lane_items WHERE doi = LOWER($3)
		UNION ALL
		SELECT authors, venue, 2 FROM followed_author_works WHERE doi = LOWER($3)
		UNION ALL
		SELECT authors, venue, 2 FROM discovery_watch_items WHERE doi = LOWER($3)
		UNION ALL
		SELECT COALESCE(parsed_authors, ''), '', 3 FROM document_citations WHERE LOWER(reference_doi) = LOWER($3)
	) m
	ORDER BY (authors <> '') DESC, (venue <> '') DESC, pref
	LIMIT 1`

// DiscoveryFeedbackSignal is one verdict as the ranking learns from it.
type DiscoveryFeedbackSignal struct {
	Title   string
	Authors string
	Venue   string
	State   DiscoveryVerdict
}

// GetDiscoveryFeedbackSignals returns the reader's most recent verdicts in one
// collection, newest first, at most limit. Only this collection's verdicts:
// a paper hidden beside one reading list says nothing about another.
func GetDiscoveryFeedbackSignals(userID, collection string, limit int) ([]DiscoveryFeedbackSignal, error) {
	rows, err := DB.Query(`
		SELECT title, authors, venue, state
		FROM discovery_feedback
		WHERE user_id = $1 AND collection = $2
		ORDER BY created_at DESC
		LIMIT $3
	`, userID, collection, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DiscoveryFeedbackSignal
	for rows.Next() {
		var f DiscoveryFeedbackSignal
		var state string
		if err := rows.Scan(&f.Title, &f.Authors, &f.Venue, &state); err != nil {
			return nil, err
		}
		f.State = DiscoveryVerdict(state)
		out = append(out, f)
	}
	return out, rows.Err()
}

// ClearDiscoveryFeedback undoes a verdict, returning the paper to the feed. It
// reports whether there was one to undo, so an "undo" that raced with another
// tab can say so instead of claiming success.
func ClearDiscoveryFeedback(userID, collection, doi string) (bool, error) {
	res, err := DB.Exec(`
		DELETE FROM discovery_feedback
		WHERE user_id = $1 AND collection = $2 AND doi = LOWER($3)
	`, userID, collection, doi)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// ListDiscoveryFeedback returns everything the reader has answered for in one
// collection, most recent first.
func ListDiscoveryFeedback(userID, collection string) ([]DiscoveryFeedback, error) {
	rows, err := DB.Query(`
		SELECT doi, title, state, created_at
		FROM discovery_feedback
		WHERE user_id = $1 AND collection = $2
		ORDER BY created_at DESC
	`, userID, collection)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []DiscoveryFeedback{}
	for rows.Next() {
		var f DiscoveryFeedback
		var state string
		if err := rows.Scan(&f.DOI, &f.Title, &state, &f.At); err != nil {
			return nil, err
		}
		f.State = DiscoveryVerdict(state)
		out = append(out, f)
	}
	return out, rows.Err()
}

// CountDiscoveryFeedback is how many papers the reader has answered for in one
// collection — what the feed shows as the size of its undo list, without
// paying to fetch the list itself.
func CountDiscoveryFeedback(userID, collection string) (int, error) {
	var n int
	err := DB.QueryRow(`
		SELECT COUNT(*) FROM discovery_feedback WHERE user_id = $1 AND collection = $2
	`, userID, collection).Scan(&n)
	return n, err
}

// ── LLM insight cache ───────────────────────────────────────────────────────

// DiscoveryInsightCache is a stored LLM ranking pass for one collection.
//
// What makes it reusable is inside the payload (the window of papers the
// model was shown) rather than a hash stored beside it: a hash could only
// answer "is the candidate set exactly what it was", which is false whenever a
// paper leaves the feed, as it does on most visits.
type DiscoveryInsightCache struct {
	Payload   []byte
	Model     string
	CreatedAt time.Time
}

// GetDiscoveryInsights returns the cached ranking for one of a user's
// collections, or nil when none has been stored yet.
func GetDiscoveryInsights(userID, collection string) (*DiscoveryInsightCache, error) {
	var c DiscoveryInsightCache
	err := DB.QueryRow(`
		SELECT payload, model, created_at
		FROM discovery_insights WHERE user_id = $1 AND collection = $2
	`, userID, collection).Scan(&c.Payload, &c.Model, &c.CreatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// SaveDiscoveryInsights stores (or replaces) the ranking pass for one
// collection.
//
// It stamps checked_at alongside created_at: generating a ranking is also the
// most thorough way of concluding a pass over the collection, and the
// scheduler reads checked_at to decide whether one is still owed.
func SaveDiscoveryInsights(userID, collection string, payload []byte, model string) error {
	_, err := DB.Exec(`
		INSERT INTO discovery_insights (user_id, collection, payload, model, created_at, checked_at)
		VALUES ($1, $2, $3, $4, NOW(), NOW())
		ON CONFLICT (user_id, collection) DO UPDATE
		SET payload    = EXCLUDED.payload,
		    model      = EXCLUDED.model,
		    created_at = NOW(),
		    checked_at = NOW()
	`, userID, collection, payload, model)
	return err
}

// HeldPaper is one paper the reader can already reach in their library, as
// discovery needs it to recognise a recommendation they have since imported:
// its DOI (possibly empty) and its title.
type HeldPaper struct {
	DOI   string
	Title string
}

// ListHeldPapers returns the DOI and title of every paper the reader can
// reach, by the same rule the candidate queries use for "owned". The candidate
// queries only drop a recommendation whose DOI matches; a paper uploaded by
// hand can carry another DOI for the same work (the preprint's against the
// publisher's) or none yet, and only its title then says it is the same paper.
func ListHeldPapers(userID string) ([]HeldPaper, error) {
	rows, err := DB.Query(`
		SELECT COALESCE(d.doi, ''), COALESCE(d.description, '')
		FROM documents d
		WHERE `+accessibleDocsPredicate, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []HeldPaper
	for rows.Next() {
		var p HeldPaper
		if err := rows.Scan(&p.DOI, &p.Title); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}
