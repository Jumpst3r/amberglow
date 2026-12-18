package db

import (
	"database/sql"
	"fmt"

	"github.com/lib/pq"
)

// ── The citation map ────────────────────────────────────────────────────────
//
// The map shows how the user's reading connects and where outside work
// touches it. Unlike discovery it is deliberately NOT scoped to one
// collection: what makes it worth drawing is where collections meet (a paper
// two reading lists both cite, an outside work citing several of them).
//
// Three sets of rows make the picture, fetched separately:
//
//   - the library's own papers, with their collection and the number of
//     papers known to cite each one;
//   - the edges between those papers — one of the user's papers citing another;
//   - the papers OUTSIDE the library that cite it, capped.
//
// A single well-cited paper can carry thousands of citers, so each library
// paper keeps only its most connected citers (those citing the most of the
// library), and the true counts are returned alongside so the UI can say how
// many were left out.

// PaperGraphPaper is one paper in the user's library.
type PaperGraphPaper struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	// Collection is the collection the paper is filed under; "" is unfiled,
	// which is a real bucket here and not a missing value.
	Collection string `json:"collection"`
	Year       string `json:"year,omitempty"`
	// Authors, Venue, VenueType and DOI are what the map's filters and its
	// author lens read: none of them places the paper, all of them say what
	// kind of paper it is.
	Authors   string `json:"authors,omitempty"`
	Venue     string `json:"venue,omitempty"`
	VenueType string `json:"venue_type,omitempty"`
	DOI       string `json:"doi,omitempty"`
	// Citers is how many distinct papers are known to cite this one, BEFORE
	// any cap is applied to what the map draws. It is the honest total, and
	// the difference between it and the drawn edges is what lets the surface
	// admit to the cap.
	Citers int `json:"citers"`
	// CitationCount is the paper's own global citation count, the one its
	// library pane shows; nil when it has never been looked up.
	CitationCount *int `json:"citation_count,omitempty"`
	// Collections is every collection the paper is filed under (Collection
	// is the first of them, which colours it).
	Collections []string `json:"collections,omitempty"`
}

// PaperGraphCiter is one paper citing the library from outside it.
//
// It has no collection because it is in none: it is not in the library at all,
// which is the whole distinction the map draws in grey.
type PaperGraphCiter struct {
	DOI     string `json:"doi"`
	Title   string `json:"title,omitempty"`
	Authors string `json:"authors,omitempty"`
	Year    string `json:"year,omitempty"`
	Venue   string `json:"venue,omitempty"`
	// VenueType is the OpenAlex source type of the venue ("journal",
	// "repository", ...), empty until the paper has been looked up.
	VenueType string `json:"venue_type,omitempty"`
	// CitedByCount is the paper's own global citation count, nil when it has
	// never been looked up — unknown is not the same thing as zero.
	CitedByCount *int `json:"cited_by_count,omitempty"`
	// Cites are the library papers it cites, already capped per paper.
	Cites []string `json:"cites"`
	// Reach is how many library papers it cites BEFORE the cap. It is what the
	// map sizes an outside paper by, so it has to be the honest number: a
	// citer that lost half its edges to the cap is no less connected for it.
	Reach int `json:"reach"`
}

// PaperGraphReference is a paper the library cites and does not hold: the
// opposite direction from a citer. One library paper citing something outside
// is a reference list; several of them citing the same thing is a gap in the
// library, and that is the only kind returned.
type PaperGraphReference struct {
	DOI     string `json:"doi"`
	Title   string `json:"title,omitempty"`
	Authors string `json:"authors,omitempty"`
	Year    string `json:"year,omitempty"`
	// CitedBy are the library papers whose reference lists name it.
	CitedBy []string `json:"cited_by"`
}

// PaperGraphRef is one library paper citing another. Direction matters: From
// cites To.
type PaperGraphRef struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// PaperGraph is the whole map, as retrieved.
type PaperGraph struct {
	Papers []PaperGraphPaper
	Citers []PaperGraphCiter
	Refs   []PaperGraphRef
	// Missing are the references the library leans on without owning.
	Missing []PaperGraphReference
}

// PaperGraphOptions bounds how much of the citation cloud the map draws.
type PaperGraphOptions struct {
	// MaxCitersPerPaper is how many outside citers one library paper may
	// bring with it. A paper with more keeps the ones citing the most of the
	// library; the rest are counted but not drawn.
	MaxCitersPerPaper int
	// MaxCiterEdges bounds the whole cloud, so a large library cannot pull an
	// unbounded payload even when no single paper trips the per-paper cap.
	MaxCiterEdges int
	// MinMissingCiters is how many library papers must cite an unowned
	// reference before it counts as missing rather than as one paper's
	// bibliography. MaxMissing bounds how many are returned.
	MinMissingCiters int
	MaxMissing       int
}

func (o PaperGraphOptions) withDefaults() PaperGraphOptions {
	if o.MaxCitersPerPaper <= 0 {
		o.MaxCitersPerPaper = 12
	}
	if o.MaxCiterEdges <= 0 {
		o.MaxCiterEdges = 6000
	}
	if o.MinMissingCiters <= 0 {
		o.MinMissingCiters = 2
	}
	if o.MaxMissing <= 0 {
		o.MaxMissing = 40
	}
	return o
}

// paperGraphPapersQuery lists the library's own papers.
//
// The citer count is a correlated subquery rather than a join so that a paper
// with no citation data at all still comes back, with a zero: a library paper
// missing from the map because nobody has cited it yet would be the map
// forgetting that the user owns it.
const paperGraphPapersQuery = `
SELECT d.id::text,
       COALESCE(NULLIF(d.description, ''), d.file_name, ''),
       COALESCE(d.collection, ''),
       COALESCE(d.pub_year, ''),
       COALESCE(d.authors, ''),
       COALESCE(d.venue, ''),
       COALESCE(d.venue_type, ''),
       COALESCE(d.doi, ''),
       (SELECT COUNT(DISTINCT LOWER(cp.citing_doi))
          FROM citing_papers cp
         WHERE cp.document_id = d.id AND cp.citing_doi <> ''),
       d.citation_count,
       ARRAY(SELECT p.path FROM ` + docCollectionPaths + ` AS p(path) ORDER BY 1)
FROM documents d
WHERE ` + accessibleDocsPredicate + `
ORDER BY d.created_at DESC
`

// paperGraphRefsQuery finds every edge with a library paper at both ends.
//
// Three sources, because one paper citing another is recorded in three
// different ways depending on how the reference was resolved, and taking only
// the first leaves most of the library looking unconnected:
//
//   - the reference parser matched the reference to a document (matched_doc_id);
//   - it only got as far as a DOI, which another accessible document has;
//   - neither, but the cited paper's own citer cache names the citing paper by
//     a DOI the library also holds — the same edge seen from the other side.
//
// Self-edges are dropped: a paper listed in its own reference list (a
// mis-parse, or a duplicate upload matched to itself) is not information.
const paperGraphRefsQuery = `
WITH acc AS (
	SELECT d.id, LOWER(NULLIF(d.doi, '')) AS doi
	FROM documents d
	WHERE ` + accessibleDocsPredicate + `
)
SELECT DISTINCT src, dst FROM (
	SELECT c.document_id::text AS src, c.matched_doc_id::text AS dst
	FROM document_citations c
	JOIN acc a ON a.id = c.document_id
	JOIN acc m ON m.id = c.matched_doc_id

	UNION

	SELECT c.document_id::text, m.id::text
	FROM document_citations c
	JOIN acc a ON a.id = c.document_id
	JOIN acc m ON m.doi = LOWER(c.reference_doi)
	WHERE COALESCE(c.reference_doi, '') <> ''

	UNION

	SELECT m.id::text, cp.document_id::text
	FROM citing_papers cp
	JOIN acc a ON a.id = cp.document_id
	JOIN acc m ON m.doi = LOWER(cp.citing_doi)
	WHERE cp.citing_doi <> ''
) e
WHERE src <> dst
`

// paperGraphCitersQuery returns the outside citers, capped per library paper.
//
// `reach` — how many of the library's papers one outside paper cites — is both
// the ranking and the point. When a paper has more citers than the map can
// draw, the ones worth keeping are the ones that tie several of the user's
// papers together; a citer that touches the library once and is never seen
// again is the least informative thing on the canvas.
//
// The final ORDER BY repeats that ranking so the overall limit, if it bites,
// takes the least connected edges rather than an arbitrary slice.
//
// A citer the reader has already answered for — hidden, or sent to the library
// and still in the ingest queue — loses its edge into the collection it was
// answered in. Feedback is per collection, so the same paper can stay on the
// map through a paper filed elsewhere; what must not happen is the map going
// on offering a paper the feed beside it has been told to stop offering.
const paperGraphCitersQuery = paperGraphCiterCTEs + `,
ranked AS (
	SELECT p.doc_id, c.doi_key, c.doi_raw, c.title, c.authors, c.pub_year,
	       c.venue, c.venue_type, c.cited_by_count, c.reach,
	       ROW_NUMBER() OVER (
	           PARTITION BY p.doc_id
	           ORDER BY c.reach DESC, c.doi_key
	       ) AS rn
	FROM (SELECT DISTINCT doi_key, doc_id FROM pairs) p
	JOIN citers c ON c.doi_key = p.doi_key
)
SELECT doc_id, doi_raw, title, authors, pub_year, venue, venue_type, cited_by_count, reach, 0
FROM ranked
WHERE rn <= $2
ORDER BY reach DESC, doi_key, doc_id
LIMIT $3
`

// paperGraphCiterCTEs is the outside cloud before anything is cut from it:
// every (citer, library paper) pair the reader may be shown, and one row per
// citer carrying what is known about it and how much of the library it cites.
//
// It is shared because the map asks the cloud three questions — "the best few
// citers of every paper", "all the citers of this one", "the citers these
// papers have in common" — and the answers must agree on what a citer is:
// which papers count as outside the library, and which have already been
// answered for. Three copies of those rules would be three chances for a paper
// hidden on one surface to turn up on another.
const paperGraphCiterCTEs = `
WITH acc AS (
	SELECT d.id, LOWER(NULLIF(d.doi, '')) AS doi
	FROM documents d
	WHERE ` + accessibleDocsPredicate + `
),
acc_paths AS (
	-- Every collection each paper is filed under, for what was answered there.
	SELECT d.id, p.path AS collection
	FROM documents d
	CROSS JOIN LATERAL ` + docCollectionPaths + ` AS p(path)
	WHERE d.id IN (SELECT id FROM acc)
),
owned AS (
	SELECT doi FROM acc WHERE doi IS NOT NULL
),
handled AS (
	SELECT collection, LOWER(doi) AS doi FROM discovery_feedback WHERE user_id = $1
),
pairs AS (
	SELECT LOWER(cp.citing_doi) AS doi_key,
	       cp.document_id::text AS doc_id,
	       cp.citing_doi        AS doi_raw,
	       cp.title, cp.authors, cp.pub_year,
	       cp.venue, cp.venue_type, cp.cited_by_count
	FROM citing_papers cp
	JOIN acc a ON a.id = cp.document_id
	WHERE cp.citing_doi <> ''
	  AND LOWER(cp.citing_doi) NOT IN (SELECT doi FROM owned)
	  AND NOT EXISTS (
	      SELECT 1 FROM handled h
	      JOIN acc_paths ap ON ap.id = a.id
	      WHERE h.doi = LOWER(cp.citing_doi)
	        AND (h.collection = ap.collection
	             OR left(ap.collection, length(h.collection) + 1) = h.collection || '/')
	  )
),
citers AS (
	SELECT doi_key,
	       MIN(doi_raw)                              AS doi_raw,
	       COALESCE(MAX(NULLIF(title, '')), '')      AS title,
	       COALESCE(MAX(NULLIF(authors, '')), '')    AS authors,
	       COALESCE(MAX(NULLIF(pub_year, '')), '')   AS pub_year,
	       COALESCE(MAX(NULLIF(venue, '')), '')      AS venue,
	       COALESCE(MAX(NULLIF(venue_type, '')), '') AS venue_type,
	       MAX(cited_by_count)                       AS cited_by_count,
	       COUNT(DISTINCT doc_id)                    AS reach
	FROM pairs
	GROUP BY doi_key
)`

// paperGraphChosenCitersTail turns a "chosen" set of citers into rows: the best
// $limit of them, each with every library paper it cites, and the size of the
// whole set alongside so a caller can say how many it was not sent.
//
// "Best" is reach first, as everywhere on the map, and then the paper's own
// citation count: among the two hundred papers that cite one of the reader's
// and nothing else of theirs, the ones the field has itself taken up are the
// ones worth the first screen.
const paperGraphChosenCitersTail = `,
top AS (
	SELECT c.doi_key
	FROM chosen ch
	JOIN citers c ON c.doi_key = ch.doi_key
	ORDER BY c.reach DESC, c.cited_by_count DESC NULLS LAST, c.doi_key
	LIMIT %s
)
SELECT p.doc_id, c.doi_raw, c.title, c.authors, c.pub_year, c.venue, c.venue_type,
       c.cited_by_count, c.reach, (SELECT COUNT(*) FROM chosen)
FROM top t
JOIN citers c ON c.doi_key = t.doi_key
JOIN (SELECT DISTINCT doi_key, doc_id FROM pairs) p ON p.doi_key = t.doi_key
ORDER BY c.reach DESC, c.cited_by_count DESC NULLS LAST, c.doi_key, p.doc_id
`

// paperGraphCitersOfQuery returns every outside citer of one library paper —
// the answer to "show me the rest" for a paper the per-paper cap cut short.
var paperGraphCitersOfQuery = paperGraphCiterCTEs + `,
chosen AS (
	SELECT DISTINCT doi_key FROM pairs WHERE doc_id = $2
)` + fmt.Sprintf(paperGraphChosenCitersTail, "$3")

// paperGraphCommonCitersQuery returns the outside papers citing ALL of the
// given library papers. It has to be asked of the database rather than of the
// drawn map: the map keeps only each paper's best few citers, and a paper that
// cites both of two much-cited papers can easily have made neither shortlist.
var paperGraphCommonCitersQuery = paperGraphCiterCTEs + `,
chosen AS (
	SELECT doi_key FROM pairs
	WHERE doc_id = ANY($2)
	GROUP BY doi_key
	HAVING COUNT(DISTINCT doc_id) = $3
)` + fmt.Sprintf(paperGraphChosenCitersTail, "$4")

// GetPaperGraph returns the citation map over every paper the user can see:
// their own uploads, their collections' papers, and the collections they have
// joined — the same document set discovery itself works over.
func GetPaperGraph(userID string, opts PaperGraphOptions) (PaperGraph, error) {
	opts = opts.withDefaults()
	var g PaperGraph

	papers, err := paperGraphPapers(userID)
	if err != nil {
		return PaperGraph{}, err
	}
	g.Papers = papers

	refs, err := paperGraphRefs(userID)
	if err != nil {
		return PaperGraph{}, err
	}
	g.Refs = refs

	citers, err := paperGraphCiters(userID, opts)
	if err != nil {
		return PaperGraph{}, err
	}
	g.Citers = citers

	missing, err := paperGraphMissing(userID, opts)
	if err != nil {
		return PaperGraph{}, err
	}
	g.Missing = missing

	return g, nil
}

func paperGraphPapers(userID string) ([]PaperGraphPaper, error) {
	rows, err := DB.Query(paperGraphPapersQuery, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []PaperGraphPaper
	for rows.Next() {
		var p PaperGraphPaper
		var citations sql.NullInt64
		if err := rows.Scan(&p.ID, &p.Title, &p.Collection, &p.Year, &p.Authors, &p.Venue, &p.VenueType, &p.DOI, &p.Citers, &citations, pq.Array(&p.Collections)); err != nil {
			return nil, err
		}
		if citations.Valid {
			n := int(citations.Int64)
			p.CitationCount = &n
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func paperGraphRefs(userID string) ([]PaperGraphRef, error) {
	rows, err := DB.Query(paperGraphRefsQuery, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []PaperGraphRef
	for rows.Next() {
		var r PaperGraphRef
		if err := rows.Scan(&r.From, &r.To); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// paperGraphCiters collapses the per-(citer, paper) rows the query returns into
// one entry per outside paper, carrying the library papers it cites.
//
// The rows arrive grouped by citer already, but the grouping is done by key
// here rather than trusted from the ordering: the overall LIMIT can cut a
// citer's rows in half, and a citer that reappears later must add its edge to
// the entry it already has rather than start a second, duplicate node.
func paperGraphCiters(userID string, opts PaperGraphOptions) ([]PaperGraphCiter, error) {
	rows, err := DB.Query(paperGraphCitersQuery, userID, opts.MaxCitersPerPaper, opts.MaxCiterEdges)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out, _, err := collectCiters(rows)
	return out, err
}

// collectCiters folds (citer, library paper) rows into one entry per citer.
// The last column is the size of the set the rows were cut from, for the
// queries that have one; it is the same on every row.
func collectCiters(rows *sql.Rows) ([]PaperGraphCiter, int, error) {
	var out []PaperGraphCiter
	total := 0
	at := make(map[string]int)
	for rows.Next() {
		var docID, doi string
		var title, authors, year, venue, venueType sql.NullString
		var cited sql.NullInt64
		var reach int
		if err := rows.Scan(&docID, &doi, &title, &authors, &year, &venue, &venueType, &cited, &reach, &total); err != nil {
			return nil, 0, err
		}
		i, ok := at[doi]
		if !ok {
			c := PaperGraphCiter{
				DOI:       doi,
				Title:     title.String,
				Authors:   authors.String,
				Year:      year.String,
				Venue:     venue.String,
				VenueType: venueType.String,
				Reach:     reach,
			}
			if cited.Valid {
				n := int(cited.Int64)
				c.CitedByCount = &n
			}
			out = append(out, c)
			i = len(out) - 1
			at[doi] = i
		}
		out[i].Cites = append(out[i].Cites, docID)
	}
	return out, total, rows.Err()
}

// Bounds on the on-demand questions. They are generous, since these are asked
// about one paper or one small selection rather than the whole library, but
// they exist so that a paper with fifty thousand citers cannot be turned into a
// payload.
const (
	maxExpandedCiters = 400
	maxCommonCiters   = 200
	maxSharedRefs     = 100
	// MaxCommonPapers is how many library papers one "in common" question may
	// name. Past a handful the intersection is empty anyway.
	MaxCommonPapers = 8
)

// GetPaperCiters returns every outside citer of one library paper, best first,
// and how many there are in all. A paper the reader cannot see has none.
func GetPaperCiters(userID, docID string) ([]PaperGraphCiter, int, error) {
	rows, err := DB.Query(paperGraphCitersOfQuery, userID, docID, maxExpandedCiters)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	return collectCiters(rows)
}

// GetCommonCiters returns the outside papers that cite every one of docIDs,
// best first, and how many there are in all.
func GetCommonCiters(userID string, docIDs []string) ([]PaperGraphCiter, int, error) {
	if len(docIDs) < 2 {
		return nil, 0, nil
	}
	rows, err := DB.Query(paperGraphCommonCitersQuery, userID, pq.Array(docIDs), len(docIDs), maxCommonCiters)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	return collectCiters(rows)
}

// paperGraphSharedRefsQuery finds the references every one of the given papers
// cites and the library does not hold — what a set of papers has in common
// looking backwards, where common citers are what it has in common looking
// forwards. A shared reference the library DOES hold is already an edge on the
// map, so it is not repeated here.
//
// Each comes back with every library paper that cites it, not only the ones
// asked about, so that drawn on the map it carries all its edges.
const paperGraphSharedRefsQuery = `
WITH acc AS (
	SELECT d.id, LOWER(NULLIF(d.doi, '')) AS doi
	FROM documents d
	WHERE ` + accessibleDocsPredicate + `
),
refs AS (
	SELECT LOWER(c.reference_doi) AS doi_key,
	       c.reference_doi        AS doi_raw,
	       c.document_id::text    AS doc_id,
	       NULLIF(c.parsed_title, '')   AS title,
	       NULLIF(c.parsed_authors, '') AS authors,
	       NULLIF(c.parsed_year, '')    AS pub_year
	FROM document_citations c
	JOIN acc a ON a.id = c.document_id
	WHERE COALESCE(c.reference_doi, '') <> ''
	  AND LOWER(c.reference_doi) NOT IN (SELECT doi FROM acc WHERE doi IS NOT NULL)
	  AND (c.matched_doc_id IS NULL OR c.matched_doc_id NOT IN (SELECT id FROM acc))
),
top AS (
	SELECT doi_key
	FROM refs
	WHERE doc_id = ANY($2)
	GROUP BY doi_key
	HAVING COUNT(DISTINCT doc_id) = $3
	ORDER BY doi_key
	LIMIT $4
),
named AS (
	SELECT r.doi_key,
	       MIN(r.doi_raw)                AS doi_raw,
	       COALESCE(MAX(r.title), '')    AS title,
	       COALESCE(MAX(r.authors), '')  AS authors,
	       COALESCE(MAX(r.pub_year), '') AS pub_year,
	       COUNT(DISTINCT r.doc_id)      AS n
	FROM refs r
	JOIN top t ON t.doi_key = r.doi_key
	GROUP BY r.doi_key
)
SELECT DISTINCT n.doi_raw, n.title, n.authors, n.pub_year, n.n, n.doi_key, r.doc_id
FROM named n
JOIN refs r ON r.doi_key = n.doi_key
ORDER BY n.n DESC, n.doi_key, r.doc_id
`

// GetSharedReferences returns the unowned references every one of docIDs cites.
func GetSharedReferences(userID string, docIDs []string) ([]PaperGraphReference, error) {
	if len(docIDs) < 2 {
		return nil, nil
	}
	rows, err := DB.Query(paperGraphSharedRefsQuery, userID, pq.Array(docIDs), len(docIDs), maxSharedRefs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return collectReferences(rows)
}

// paperGraphMissingQuery finds the references the library keeps citing and does
// not hold.
//
// Only references that resolved to a DOI can be counted: two reference strings
// are the same paper when their DOIs agree, and nothing weaker than that is
// safe to group on. "Not held" is checked both ways a held paper can be
// recognised — its DOI is one of the library's, or the parser matched the
// reference to a document the reader can see.
const paperGraphMissingQuery = `
WITH acc AS (
	SELECT d.id, LOWER(NULLIF(d.doi, '')) AS doi
	FROM documents d
	WHERE ` + accessibleDocsPredicate + `
),
refs AS (
	SELECT LOWER(c.reference_doi) AS doi_key,
	       c.reference_doi        AS doi_raw,
	       c.document_id::text    AS doc_id,
	       NULLIF(c.parsed_title, '')   AS title,
	       NULLIF(c.parsed_authors, '') AS authors,
	       NULLIF(c.parsed_year, '')    AS pub_year
	FROM document_citations c
	JOIN acc a ON a.id = c.document_id
	WHERE COALESCE(c.reference_doi, '') <> ''
	  AND LOWER(c.reference_doi) NOT IN (SELECT doi FROM acc WHERE doi IS NOT NULL)
	  AND (c.matched_doc_id IS NULL OR c.matched_doc_id NOT IN (SELECT id FROM acc))
),
top AS (
	SELECT doi_key,
	       MIN(doi_raw)                AS doi_raw,
	       COALESCE(MAX(title), '')    AS title,
	       COALESCE(MAX(authors), '')  AS authors,
	       COALESCE(MAX(pub_year), '') AS pub_year,
	       COUNT(DISTINCT doc_id)      AS n
	FROM refs
	GROUP BY doi_key
	HAVING COUNT(DISTINCT doc_id) >= $2
	ORDER BY n DESC, doi_key
	LIMIT $3
)
SELECT DISTINCT t.doi_raw, t.title, t.authors, t.pub_year, t.n, t.doi_key, r.doc_id
FROM top t
JOIN refs r ON r.doi_key = t.doi_key
ORDER BY t.n DESC, t.doi_key, r.doc_id
`

func paperGraphMissing(userID string, opts PaperGraphOptions) ([]PaperGraphReference, error) {
	rows, err := DB.Query(paperGraphMissingQuery, userID, opts.MinMissingCiters, opts.MaxMissing)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return collectReferences(rows)
}

// collectReferences folds (reference, citing library paper) rows into one entry
// per reference.
func collectReferences(rows *sql.Rows) ([]PaperGraphReference, error) {
	var out []PaperGraphReference
	at := make(map[string]int)
	for rows.Next() {
		var doi, title, authors, year, key, docID string
		var n int
		if err := rows.Scan(&doi, &title, &authors, &year, &n, &key, &docID); err != nil {
			return nil, err
		}
		i, ok := at[key]
		if !ok {
			out = append(out, PaperGraphReference{DOI: doi, Title: title, Authors: authors, Year: year})
			i = len(out) - 1
			at[key] = i
		}
		out[i].CitedBy = append(out[i].CitedBy, docID)
	}
	return out, rows.Err()
}
