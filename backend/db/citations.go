package db

import (
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/lib/pq"
)

type Citation struct {
	ID            int        `json:"id"`
	DocumentID    string     `json:"document_id"`
	RawReference  string     `json:"raw_reference"`
	ParsedTitle   string     `json:"parsed_title"`
	ParsedAuthors string     `json:"parsed_authors"`
	ParsedYear    string     `json:"parsed_year"`
	MatchedDocID  *string    `json:"matched_doc_id"`
	DblpRec       string     `json:"dblp_rec"`
	DblpCheckedAt *time.Time `json:"dblp_checked_at"`
	ReferenceDOI  string     `json:"reference_doi"`
	CreatedAt     time.Time  `json:"created_at"`
}

type CitationEdge struct {
	SourceDocID   string  `json:"source_doc_id"`
	SourceLabel   string  `json:"source_label"`
	RawReference  string  `json:"raw_reference"`
	ParsedTitle   string  `json:"parsed_title"`
	ParsedAuthors string  `json:"parsed_authors"`
	ParsedYear    string  `json:"parsed_year"`
	MatchedDocID  *string `json:"matched_doc_id"`
	MatchedLabel  string  `json:"matched_label,omitempty"`
	DblpRec       string  `json:"dblp_rec"`
	ReferenceDOI  string  `json:"reference_doi"`
}

func InsertCitations(docID string, citations []Citation) error {
	if len(citations) == 0 {
		return nil
	}
	tx, err := DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	stmt, err := tx.Prepare(`
		INSERT INTO document_citations (document_id, raw_reference, parsed_title, parsed_authors, parsed_year, matched_doc_id, dblp_rec, reference_doi)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
	`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	for _, c := range citations {
		_, err := stmt.Exec(docID, c.RawReference, c.ParsedTitle, c.ParsedAuthors, c.ParsedYear, c.MatchedDocID, c.DblpRec, c.ReferenceDOI)
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

// DeleteCitationsByDocID removes all outgoing reference rows for a document.
func DeleteCitationsByDocID(docID string) error {
	_, err := DB.Exec(`DELETE FROM document_citations WHERE document_id = $1`, docID)
	return err
}

func GetCitationsByDocID(docID string) ([]Citation, error) {
	rows, err := DB.Query(`
		SELECT id, document_id, raw_reference, parsed_title, parsed_authors, parsed_year, matched_doc_id, dblp_rec, dblp_checked_at, reference_doi, created_at
		FROM document_citations WHERE document_id = $1 ORDER BY id
	`, docID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var citations []Citation
	for rows.Next() {
		var c Citation
		if err := rows.Scan(&c.ID, &c.DocumentID, &c.RawReference, &c.ParsedTitle, &c.ParsedAuthors, &c.ParsedYear, &c.MatchedDocID, &c.DblpRec, &c.DblpCheckedAt, &c.ReferenceDOI, &c.CreatedAt); err != nil {
			return nil, err
		}
		citations = append(citations, c)
	}
	return citations, rows.Err()
}

func GetCitationGraph(userID string, collections []string) ([]CitationEdge, error) {
	query := `
		SELECT
			c.document_id,
			d.description,
			c.raw_reference,
			c.parsed_title,
			c.parsed_authors,
			c.parsed_year,
			c.matched_doc_id,
			COALESCE(md.description, ''),
			c.dblp_rec,
			COALESCE(c.reference_doi, '')
		FROM document_citations c
		JOIN documents d ON d.id = c.document_id
		-- A reference matched to a paper now in the trash still shows as a
		-- reference; it just stops being a link to a document the reader has.
		LEFT JOIN documents md ON md.id = c.matched_doc_id AND md.deleted_at IS NULL
		WHERE d.deleted_at IS NULL
		  AND (d.user_id = $1 OR EXISTS (SELECT 1 FROM document_collections dc WHERE dc.document_id = d.id AND dc.collection_id IN ` + memberCollectionIDs + `))`
	args := []interface{}{userID}
	if len(collections) > 0 {
		// Scoping the graph to a collection includes the collections nested
		// inside it, so a parent draws the papers on every shelf under it —
		// the same set opening it in the library shows.
		args = append(args, pq.Array(collections))
		query += ` AND ` + InCollectionSubtreeByPath("d.collection", "$2")
	}
	query += ` ORDER BY d.created_at DESC, c.id`
	rows, err := DB.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var edges []CitationEdge
	for rows.Next() {
		var e CitationEdge
		if err := rows.Scan(&e.SourceDocID, &e.SourceLabel, &e.RawReference, &e.ParsedTitle, &e.ParsedAuthors, &e.ParsedYear, &e.MatchedDocID, &e.MatchedLabel, &e.DblpRec, &e.ReferenceDOI); err != nil {
			return nil, err
		}
		edges = append(edges, e)
	}
	return edges, rows.Err()
}

type ExternalPaper struct {
	Title   string `json:"title"`
	Authors string `json:"authors"`
	Year    string `json:"year"`
	CitedBy int    `json:"cited_by"`
	DblpURL string `json:"dblp_url"`
	DblpRec string `json:"dblp_rec"`
	DOI     string `json:"doi,omitempty"`
}

// GetMostCitedExternalPapers returns the papers cited by at least two documents
// in the user's library that are not themselves in it. The count is of distinct
// citing documents, not of reference rows: a paper listed twice in one
// document's bibliography — which happens when two sources spell the same
// reference differently — is one citing document, not two.
func GetMostCitedExternalPapers(userID string, limit int) ([]ExternalPaper, error) {
	rows, err := DB.Query(`
		SELECT c.parsed_title, c.parsed_authors, c.parsed_year,
		       COUNT(DISTINCT c.document_id) AS cite_count,
		       COALESCE(MAX(c.dblp_rec), ''),
		       COALESCE(MAX(c.reference_doi), '')
		FROM document_citations c
		JOIN documents d ON d.id = c.document_id
		WHERE d.deleted_at IS NULL
		  AND (d.user_id = $1 OR EXISTS (SELECT 1 FROM document_collections dc WHERE dc.document_id = d.id AND dc.collection_id IN `+memberCollectionIDs+`))
		  AND c.matched_doc_id IS NULL
		  AND c.parsed_title != ''
		GROUP BY c.parsed_title, c.parsed_authors, c.parsed_year
		HAVING COUNT(DISTINCT c.document_id) >= 2
		ORDER BY cite_count DESC
		LIMIT $2
	`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var papers []ExternalPaper
	for rows.Next() {
		var p ExternalPaper
		if err := rows.Scan(&p.Title, &p.Authors, &p.Year, &p.CitedBy, &p.DblpRec, &p.DOI); err != nil {
			return nil, err
		}
		if p.DblpRec != "" {
			p.DblpURL = fmt.Sprintf("https://dblp.uni-trier.de/rec/%s", p.DblpRec)
		}
		papers = append(papers, p)
	}
	return papers, rows.Err()
}

// ExternalCitationGroup is one distinct (title, authors, year) spelling of a
// reference that matches nothing in the library, with the documents citing it.
// Callers merge spellings of the same work — case, punctuation, a DOI on one
// and not another — which SQL grouping on the raw strings cannot.
type ExternalCitationGroup struct {
	Title      string
	Authors    string
	Year       string
	DblpRec    string
	DOI        string
	CitingDocs []string
}

// ListExternalCitationGroups returns every unmatched reference spelling cited
// across the user's library, with the ids of the documents citing it. Unlike
// GetMostCitedExternalPapers it applies no threshold or limit, because two
// spellings cited once each may be one paper cited twice.
func ListExternalCitationGroups(userID string) ([]ExternalCitationGroup, error) {
	rows, err := DB.Query(`
		SELECT c.parsed_title, c.parsed_authors, c.parsed_year,
		       COALESCE(MAX(c.dblp_rec), ''),
		       COALESCE(MAX(c.reference_doi), ''),
		       array_agg(DISTINCT c.document_id::text)
		FROM document_citations c
		JOIN documents d ON d.id = c.document_id
		WHERE d.deleted_at IS NULL
		  AND (d.user_id = $1 OR EXISTS (SELECT 1 FROM document_collections dc WHERE dc.document_id = d.id AND dc.collection_id IN `+memberCollectionIDs+`))
		  AND c.matched_doc_id IS NULL
		  AND c.parsed_title != ''
		GROUP BY c.parsed_title, c.parsed_authors, c.parsed_year
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ExternalCitationGroup
	for rows.Next() {
		var g ExternalCitationGroup
		if err := rows.Scan(&g.Title, &g.Authors, &g.Year, &g.DblpRec, &g.DOI, pq.Array(&g.CitingDocs)); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// ── Citing papers (papers that cite a document) ─────────────────────────────

// CitingPaper represents a paper that cites a document in the user's library,
// as reported by OpenCitations, OpenAlex, or both.
type CitingPaper struct {
	ID         int    `json:"id"`
	DocumentID string `json:"document_id"`
	CitingDOI  string `json:"citing_doi"`
	Title      string `json:"title"`
	Authors    string `json:"authors"`
	PubYear    string `json:"pub_year"`
	Venue      string `json:"venue"`
	// CitedByCount is the citing paper's own global citation count, nil when
	// it has not been looked up (as opposed to a genuine 0).
	CitedByCount *int `json:"cited_by_count"`
	// VenueType is the OpenAlex source type of the paper's primary location
	// ("journal", "conference", "repository", ...), "" when unknown.
	VenueType string    `json:"venue_type"`
	FetchedAt time.Time `json:"fetched_at"`
}

// GetCitingPapersByDocID returns the cached list of papers that cite docID.
func GetCitingPapersByDocID(docID string) ([]CitingPaper, error) {
	rows, err := DB.Query(`
		SELECT id, document_id, citing_doi, title, authors, pub_year, venue,
		       cited_by_count, venue_type, fetched_at
		FROM citing_papers WHERE document_id = $1 ORDER BY id
	`, docID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var papers []CitingPaper
	for rows.Next() {
		var p CitingPaper
		var cited sql.NullInt64
		if err := rows.Scan(&p.ID, &p.DocumentID, &p.CitingDOI, &p.Title, &p.Authors, &p.PubYear, &p.Venue,
			&cited, &p.VenueType, &p.FetchedAt); err != nil {
			return nil, err
		}
		if cited.Valid {
			n := int(cited.Int64)
			p.CitedByCount = &n
		}
		papers = append(papers, p)
	}
	return papers, rows.Err()
}

// CitingRetainCap bounds how many citing papers one document keeps cached
// across refreshes (see UpsertCitingPapers).
const CitingRetainCap = 300

// UpsertCitingPapers stores a freshly fetched citing-paper list for docID.
//
// Every paper in the new list replaces its cached row. Rows the new list does
// not mention are kept, newest publication first, until the document holds
// CitingRetainCap rows. A fetch is a bounded sample of a paper's citers (the
// newest and the most cited), so a citer missing from this sample was not
// withdrawn; it was crowded out by newer work. Replacing the whole cache made
// such papers vanish from a reader's discovery feed without any action of
// theirs. A row is only kept while the document still has the DOI it was
// fetched for, so a corrected DOI never carries another paper's citers.
//
// A citer's first_seen_at survives the replacement, so "new since your last
// visit" means new to the reader, not re-fetched. An empty slice changes
// nothing but the count raise.
func UpsertCitingPapers(docID string, papers []CitingPaper) error {
	tx, err := DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var forDOI string
	if err := tx.QueryRow(`SELECT LOWER(COALESCE(doi, '')) FROM documents WHERE id = $1`, docID).Scan(&forDOI); err != nil && err != sql.ErrNoRows {
		return err
	}

	fresh := make([]string, 0, len(papers))
	for _, p := range papers {
		fresh = append(fresh, strings.ToLower(strings.TrimSpace(p.CitingDOI)))
	}

	// When each fresh citer was first seen, before its row is replaced.
	firstSeen := map[string]time.Time{}
	rows, err := tx.Query(`
		SELECT LOWER(citing_doi), MIN(first_seen_at) FROM citing_papers
		WHERE document_id = $1 AND for_doi = $2 AND LOWER(citing_doi) = ANY($3)
		GROUP BY LOWER(citing_doi)`, docID, forDOI, pq.Array(fresh))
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

	if _, err := tx.Exec(`
		DELETE FROM citing_papers
		WHERE document_id = $1 AND (for_doi <> $2 OR LOWER(citing_doi) = ANY($3))`,
		docID, forDOI, pq.Array(fresh)); err != nil {
		return err
	}
	// Trim the retained rows so they and the new list fit the cap together.
	if _, err := tx.Exec(`
		DELETE FROM citing_papers WHERE id IN (
			SELECT id FROM citing_papers WHERE document_id = $1
			ORDER BY NULLIF(pub_year, '') DESC NULLS LAST, cited_by_count DESC NULLS LAST, id DESC
			OFFSET GREATEST($2::int, 0)
		)`, docID, CitingRetainCap-len(papers)); err != nil {
		return err
	}

	if len(papers) > 0 {
		stmt, err := tx.Prepare(`
			INSERT INTO citing_papers (document_id, citing_doi, title, authors, pub_year, venue,
			                           cited_by_count, venue_type, citation_count_fetched_at,
			                           for_doi, first_seen_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7::integer, $8,
			        CASE WHEN $7::integer IS NULL THEN NULL ELSE NOW() END,
			        $9, COALESCE($10::timestamptz, NOW()))
		`)
		if err != nil {
			return err
		}
		defer stmt.Close()

		for i, p := range papers {
			var cited sql.NullInt64
			if p.CitedByCount != nil {
				cited = sql.NullInt64{Int64: int64(*p.CitedByCount), Valid: true}
			}
			var seen sql.NullTime
			if at, ok := firstSeen[fresh[i]]; ok {
				seen = sql.NullTime{Time: at, Valid: true}
			}
			if _, err := stmt.Exec(docID, p.CitingDOI, p.Title, p.Authors, p.PubYear, p.Venue, cited, p.VenueType, forDOI, seen); err != nil {
				return err
			}
		}
	}
	if _, err := tx.Exec(raiseCitationCountSQL, docID); err != nil {
		return err
	}
	return tx.Commit()
}

// raiseCitationCountSQL lifts a document's stored cited-by count to the number
// of citing papers cached for it, when the count is lower. The two come from
// different calls — the count from one source's total, the list merged from
// OpenCitations and OpenAlex — so the list can outgrow a stale or undercounted
// total. The detail pane shows the larger of the two; the library column,
// sort and cards read the stored count, so without this the two disagree.
//
// Only a count that was already fetched is raised. A paper whose count was
// never fetched is left for the backfill, which asks the sources for the real
// total; stamping it from the list length would hide it from that stage.
// The count is never lowered: the list is capped by enrichment limits, so a
// shorter list is not evidence of fewer citations.
const raiseCitationCountSQL = `
	UPDATE documents d
	SET citation_count = c.n, updated_at = NOW()
	FROM (SELECT COUNT(*)::int AS n FROM citing_papers WHERE document_id = $1) c
	WHERE d.id = $1
	  AND d.deleted_at IS NULL
	  AND d.citation_count_fetched_at IS NOT NULL
	  AND COALESCE(d.citation_count, 0) < c.n`

// RaiseCitationCountToCitingPapers applies raiseCitationCountSQL on its own,
// for a citing list that was cached before UpsertCitingPapers kept the count
// in step. It reports whether the stored count changed.
func RaiseCitationCountToCitingPapers(docID string) (bool, error) {
	res, err := DB.Exec(raiseCitationCountSQL, docID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// MarkCitedByChecked records that the cited-by sources answered for docID's
// current DOI, so an empty result can be served from the database until it is
// stale instead of asking the sources again on every open.
func MarkCitedByChecked(docID, doi string) error {
	_, err := DB.Exec(`
		UPDATE documents SET cited_by_checked_at = NOW(), cited_by_checked_doi = LOWER($2)
		WHERE id = $1 AND deleted_at IS NULL`, docID, doi)
	return err
}

// CitedByCheckedSince reports whether the cited-by sources answered for this
// exact DOI after since. A DOI changed by a metadata edit invalidates the check.
func CitedByCheckedSince(docID, doi string, since time.Time) (bool, error) {
	var fresh bool
	err := DB.QueryRow(`
		SELECT COALESCE(cited_by_checked_at > $3 AND cited_by_checked_doi = LOWER($2), FALSE)
		FROM documents WHERE id = $1 AND deleted_at IS NULL`, docID, doi, since).Scan(&fresh)
	if err == sql.ErrNoRows {
		return false, nil
	}
	return fresh, err
}

// ── Citation trends ─────────────────────────────────────────────────────────

// CitationsByYear holds annual citation counts for a document.
type CitationsByYear struct {
	Year  string `json:"year"`
	Count int    `json:"count"`
}

// GetCitationTrendsByUserID returns per-year citation counts for all documents
// owned by a user, keyed by document ID.
func GetCitationTrendsByUserID(userID string) (map[string][]CitationsByYear, error) {
	rows, err := DB.Query(`
		SELECT cp.document_id, cp.pub_year, COUNT(*) AS cnt
		FROM citing_papers cp
		JOIN documents d ON d.id = cp.document_id
		WHERE d.user_id = $1 AND d.deleted_at IS NULL AND cp.pub_year != ''
		GROUP BY cp.document_id, cp.pub_year
		ORDER BY cp.document_id, cp.pub_year
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	result := make(map[string][]CitationsByYear)
	for rows.Next() {
		var docID, year string
		var count int
		if err := rows.Scan(&docID, &year, &count); err != nil {
			return nil, err
		}
		result[docID] = append(result[docID], CitationsByYear{Year: year, Count: count})
	}
	return result, rows.Err()
}

// GetCitationsByYear returns per-year incoming citation counts for a single document
// by aggregating the pub_year of citing papers.
func GetCitationsByYear(docID string) ([]CitationsByYear, error) {
	rows, err := DB.Query(`
		SELECT pub_year, COUNT(*) AS cnt
		FROM citing_papers
		WHERE document_id = $1 AND pub_year != ''
		GROUP BY pub_year
		ORDER BY pub_year
	`, docID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var result []CitationsByYear
	for rows.Next() {
		var cy CitationsByYear
		if err := rows.Scan(&cy.Year, &cy.Count); err != nil {
			return nil, err
		}
		result = append(result, cy)
	}
	return result, rows.Err()
}

// titleRetryInterval is how long we wait before re-attempting to resolve a
// citing paper's title from OpenAlex after an attempt that came back empty. It
// keeps DOIs OpenAlex cannot title from being re-queried on every discovery
// visit while still retrying occasionally in case coverage improves.
const titleRetryInterval = "30 days"

// ListCitingDOIsMissingTitle returns distinct citing DOIs among the user's
// accessible documents whose cached rows have no title yet and have not been
// attempted within titleRetryInterval (NULL title_fetched_at, i.e. never
// attempted, always qualifies). These are candidates for OpenAlex title
// backfill, capped at limit.
func ListCitingDOIsMissingTitle(userID string, limit int) ([]string, error) {
	rows, err := DB.Query(`
		SELECT DISTINCT cp.citing_doi
		FROM citing_papers cp
		JOIN documents d ON d.id = cp.document_id
		WHERE d.deleted_at IS NULL
		  AND (d.user_id = $1 OR EXISTS (SELECT 1 FROM document_collections dc WHERE dc.document_id = d.id AND dc.collection_id IN `+memberCollectionIDs+`))
		  AND cp.citing_doi != ''
		  AND cp.title = ''
		  AND (cp.title_fetched_at IS NULL
		       OR cp.title_fetched_at < NOW() - INTERVAL '`+titleRetryInterval+`')
		ORDER BY cp.citing_doi
		LIMIT $2
	`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var dois []string
	for rows.Next() {
		var doi string
		if err := rows.Scan(&doi); err != nil {
			return nil, err
		}
		dois = append(dois, doi)
	}
	return dois, rows.Err()
}

// FillCitingPaperTitle writes the bibliographic metadata OpenAlex supplied for a
// citing DOI onto every currently-untitled row for that DOI, and marks the
// attempt so the retry throttle applies. Matching is case-insensitive because
// citing DOIs are stored as upstream returned them. Empty author/year/venue
// values from OpenAlex do not overwrite anything a row already had.
func FillCitingPaperTitle(citingDOI, title, authors, pubYear, venue string) error {
	_, err := DB.Exec(`
		UPDATE citing_papers
		SET title = $2,
		    authors = CASE WHEN authors = '' THEN $3 ELSE authors END,
		    pub_year = CASE WHEN pub_year = '' THEN $4 ELSE pub_year END,
		    venue = CASE WHEN venue = '' THEN $5 ELSE venue END,
		    title_fetched_at = NOW()
		WHERE LOWER(citing_doi) = LOWER($1) AND title = ''
	`, citingDOI, title, authors, pubYear, venue)
	return err
}

// MarkCitingTitleAttempted stamps title_fetched_at on the still-untitled rows
// for the given citing DOIs so DOIs OpenAlex could not resolve wait out the
// retry interval instead of being re-queried on the next discovery visit.
func MarkCitingTitleAttempted(citingDOIs []string) error {
	if len(citingDOIs) == 0 {
		return nil
	}
	_, err := DB.Exec(`
		UPDATE citing_papers
		SET title_fetched_at = NOW()
		WHERE LOWER(citing_doi) = ANY($1) AND title = ''
	`, pq.Array(lowerAll(citingDOIs)))
	return err
}

// citationCountRefreshInterval is how long a citing paper's global citation
// count is trusted before it is looked up again. Counts drift, but a month-old
// figure ranks a reading list just as well as today's, and the interval also
// throttles DOIs OpenAlex does not know: they are stamped as attempted and wait
// it out instead of being re-queried on every discovery visit.
const citationCountRefreshInterval = "30 days"

// ListCitingDOIsNeedingCounts returns distinct citing DOIs among the user's
// accessible documents whose global citation count was never looked up, or was
// looked up longer than citationCountRefreshInterval ago, capped at limit.
// Never-looked-up DOIs come first, so a fresh library fills before an old one
// refreshes.
func ListCitingDOIsNeedingCounts(userID string, limit int) ([]string, error) {
	rows, err := DB.Query(`
		SELECT LOWER(cp.citing_doi) AS doi,
		       BOOL_OR(cp.citation_count_fetched_at IS NULL) AS never
		FROM citing_papers cp
		JOIN documents d ON d.id = cp.document_id
		WHERE d.deleted_at IS NULL
		  AND (d.user_id = $1 OR EXISTS (SELECT 1 FROM document_collections dc WHERE dc.document_id = d.id AND dc.collection_id IN `+memberCollectionIDs+`))
		  AND cp.citing_doi != ''
		  AND (cp.citation_count_fetched_at IS NULL
		       OR cp.citation_count_fetched_at < NOW() - INTERVAL '`+citationCountRefreshInterval+`')
		GROUP BY LOWER(cp.citing_doi)
		ORDER BY never DESC, doi
		LIMIT $2
	`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var dois []string
	for rows.Next() {
		var doi string
		var never bool
		if err := rows.Scan(&doi, &never); err != nil {
			return nil, err
		}
		dois = append(dois, doi)
	}
	return dois, rows.Err()
}

// FilterCitingDOIsNeedingCounts narrows dois to those with at least one
// citing_papers row whose citation count was never looked up, or was looked up
// longer than citationCountRefreshInterval ago. It is the throttle for the
// feed's inline lookup: a DOI OpenAlex does not know has been stamped as
// attempted, so it drops out here instead of being re-queried on every visit.
// Results are lower-cased.
func FilterCitingDOIsNeedingCounts(dois []string) ([]string, error) {
	if len(dois) == 0 {
		return nil, nil
	}
	rows, err := DB.Query(`
		SELECT DISTINCT LOWER(citing_doi)
		FROM citing_papers
		WHERE LOWER(citing_doi) = ANY($1)
		  AND (citation_count_fetched_at IS NULL
		       OR citation_count_fetched_at < NOW() - INTERVAL '`+citationCountRefreshInterval+`')
	`, pq.Array(lowerAll(dois)))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []string
	for rows.Next() {
		var doi string
		if err := rows.Scan(&doi); err != nil {
			return nil, err
		}
		out = append(out, doi)
	}
	return out, rows.Err()
}

// CitingImpact is what one OpenAlex lookup says about a citing paper's
// standing: its global citation count and the kind of venue it appeared in.
type CitingImpact struct {
	CitedByCount int
	VenueType    string
}

// FillCitingPaperImpact writes citation counts and venue types onto every row
// for each citing DOI (matched case-insensitively), and stamps every DOI in
// attempted — found or not — so the refresh throttle applies to both. An empty
// venue type never overwrites a known one.
func FillCitingPaperImpact(found map[string]CitingImpact, attempted []string) error {
	tx, err := DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck

	if len(found) > 0 {
		stmt, err := tx.Prepare(`
			UPDATE citing_papers
			SET cited_by_count = $2,
			    venue_type = CASE WHEN $3 = '' THEN venue_type ELSE $3 END,
			    citation_count_fetched_at = NOW()
			WHERE LOWER(citing_doi) = LOWER($1)
		`)
		if err != nil {
			return err
		}
		defer stmt.Close()
		for doi, imp := range found {
			if _, err := stmt.Exec(doi, imp.CitedByCount, imp.VenueType); err != nil {
				return err
			}
		}
	}
	if len(attempted) > 0 {
		if _, err := tx.Exec(`
			UPDATE citing_papers
			SET citation_count_fetched_at = NOW()
			WHERE LOWER(citing_doi) = ANY($1)
			  AND (citation_count_fetched_at IS NULL
			       OR citation_count_fetched_at < NOW() - INTERVAL '`+citationCountRefreshInterval+`')
		`, pq.Array(lowerAll(attempted))); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// lowerAll lower-cases every string in s, returning a new slice.
func lowerAll(s []string) []string {
	out := make([]string, len(s))
	for i, v := range s {
		out[i] = strings.ToLower(v)
	}
	return out
}

// CountCitingPapersByDocID returns how many citing papers are cached for docID.
func CountCitingPapersByDocID(docID string) (int, error) {
	var n int
	err := DB.QueryRow(`SELECT COUNT(*) FROM citing_papers WHERE document_id = $1`, docID).Scan(&n)
	return n, err
}
