package db

import (
	"strconv"
	"strings"
	"unicode"

	"github.com/lib/pq"
)

// SearchHit is one document matching a library search, with the field that
// matched so the UI can say why a result is there.
type SearchHit struct {
	ID          string  `json:"id"`
	FileName    string  `json:"file_name"`
	Description string  `json:"description"`
	Authors     string  `json:"authors"`
	Venue       string  `json:"venue"`
	PubYear     string  `json:"pub_year"`
	DOI         string  `json:"doi"`
	Collection  string  `json:"collection"`
	Rank        float64 `json:"rank"`
	// MatchedIn names the places the query was found: "metadata", "abstract",
	// "notes", "highlights", "tags".
	MatchedIn []string `json:"matched_in"`
	// Snippet is a short excerpt around the match in the notes or highlights.
	// Matching terms are delimited by the literal markers [[hl]] and [[/hl]]
	// rather than HTML: ts_headline does not escape the source text, so its
	// default <b> markup would carry whatever a note happens to contain. The
	// client renders the markers as elements and escapes everything else.
	Snippet string `json:"snippet,omitempty"`
	// AbstractSnippet is the passage of the abstract the query landed in,
	// marked up the same way, with "…" where it starts or stops mid-abstract.
	// Kept apart from Snippet so the library can show it as the abstract it is.
	AbstractSnippet string `json:"abstract_snippet,omitempty"`
}

// abstractHeadline is how much of an abstract an excerpt shows: about two
// lines, around the words the query landed on.
const abstractHeadline = `'MaxWords=34, MinWords=14, ShortWord=2, MaxFragments=1, StartSel=[[hl]], StopSel=[[/hl]]'`

// abstractEdge is how much of each end of an abstract is read back to tell
// whether an excerpt starts at its beginning or stops at its end.
const abstractEdge = 120

// elideExcerpt puts "…" on the side of an excerpt where the abstract goes on,
// so a passage cut from the middle does not read as the whole abstract. head
// and tail are the abstract's first and last abstractEdge characters.
func elideExcerpt(excerpt, head, tail string) string {
	excerpt = strings.TrimSpace(excerpt)
	if excerpt == "" {
		return ""
	}
	flat := func(s string) string {
		s = strings.NewReplacer("[[hl]]", "", "[[/hl]]", "").Replace(s)
		return strings.Join(strings.Fields(s), " ")
	}
	text, head, tail := flat(excerpt), flat(head), flat(tail)
	// Compare on a stretch short enough to lie inside the ends that were read.
	probe := func(s string, fromEnd bool) string {
		r := []rune(s)
		if len(r) > 24 {
			if fromEnd {
				return string(r[len(r)-24:])
			}
			return string(r[:24])
		}
		return s
	}
	if !strings.HasPrefix(head, probe(text, false)) {
		excerpt = "…" + excerpt
	}
	// A passage that stops at the end of a sentence reads as finished; only
	// one cut mid-sentence needs the mark.
	if !strings.HasSuffix(tail, probe(text, true)) && !strings.HasSuffix(text, ".") &&
		!strings.HasSuffix(text, "?") && !strings.HasSuffix(text, "!") {
		excerpt += "…"
	}
	return excerpt
}

// SearchLibrary runs a full-text search across a user's documents, their
// notes, their highlights and their tag names.
//
// The query is parsed with websearch_to_tsquery, so a reader can type what
// they would type into a search engine — quoted phrases, OR, and a leading
// minus to exclude — without learning tsquery syntax.
//
// Results are ranked by ts_rank_cd over the weighted document vector, with
// notes and highlight matches folded in, and capped at limit.
func SearchLibrary(userID, query string, limit int) ([]SearchHit, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return []SearchHit{}, nil
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}

	rows, err := DB.Query(`
		WITH q AS (SELECT websearch_to_tsquery('english', $2) AS tsq,
		                  websearch_to_tsquery('simple',  $2) AS tsq_simple,
		                  CASE WHEN $4 = '' THEN NULL ELSE to_tsquery('simple', $4) END AS tsq_prefix),
		doc_match AS (
			SELECT d.id,
			       ts_rank_cd(d.search_vector, q.tsq) +
			       ts_rank_cd(d.search_vector, q.tsq_simple) AS rank,
			       'metadata' AS source,
			       '' AS snippet
			FROM documents d, q
			WHERE d.user_id = $1 AND d.deleted_at IS NULL
			  AND (d.search_vector @@ q.tsq OR d.search_vector @@ q.tsq_simple)
		),
		-- The abstract is in search_vector too, but a hit there is reported as
		-- metadata, which does not say the abstract is why the paper is here.
		-- This names it, with the passage, and also matches its words as
		-- prefixes so the excerpt keeps up with a word still being typed. Its
		-- rank is small: doc_match has already counted a whole-word match.
		abstract_match AS (
			SELECT d.id,
			       0.05 AS rank,
			       'abstract' AS source,
			       CASE WHEN to_tsvector('english', d.abstract) @@ q.tsq
			            THEN ts_headline('english', d.abstract, q.tsq, `+abstractHeadline+`)
			            ELSE ts_headline('simple', d.abstract, q.tsq_prefix, `+abstractHeadline+`) END AS snippet
			FROM documents d, q
			WHERE d.user_id = $1 AND d.deleted_at IS NULL
			  AND d.abstract <> ''
			  AND (to_tsvector('english', d.abstract) @@ q.tsq
			       OR to_tsvector('simple', d.abstract) @@ q.tsq_prefix)
		),
		note_match AS (
			SELECT d.id,
			       0.35 AS rank,
			       'notes' AS source,
			       ts_headline('english', n.markdown, q.tsq,
			                   'MaxWords=28, MinWords=10, ShortWord=3, MaxFragments=1, StartSel=[[hl]], StopSel=[[/hl]]') AS snippet
			FROM documents d
			JOIN document_notes n ON n.document_id = d.id, q
			WHERE d.user_id = $1 AND d.deleted_at IS NULL
			  AND n.markdown <> ''
			  AND to_tsvector('english', n.markdown) @@ q.tsq
		),
		highlight_match AS (
			SELECT d.id,
			       0.30 AS rank,
			       'highlights' AS source,
			       ts_headline('english', h.selected_text || ' ' || h.note, q.tsq,
			                   'MaxWords=28, MinWords=10, ShortWord=3, MaxFragments=1, StartSel=[[hl]], StopSel=[[/hl]]') AS snippet
			FROM documents d
			JOIN highlights h ON h.document_id = d.id AND h.user_id = $1, q
			WHERE d.user_id = $1 AND d.deleted_at IS NULL
			  AND to_tsvector('english', h.selected_text || ' ' || h.note) @@ q.tsq
		),
		tag_match AS (
			SELECT d.id, 0.25 AS rank, 'tags' AS source, t.name AS snippet
			FROM documents d
			JOIN document_tags dt ON dt.document_id = d.id
			JOIN tags t ON t.id = dt.tag_id AND t.user_id = $1, q
			WHERE d.user_id = $1 AND d.deleted_at IS NULL
			  AND to_tsvector('simple', t.name) @@ q.tsq_simple
		),
		all_matches AS (
			SELECT * FROM doc_match
			UNION ALL SELECT * FROM abstract_match
			UNION ALL SELECT * FROM note_match
			UNION ALL SELECT * FROM highlight_match
			UNION ALL SELECT * FROM tag_match
		),
		grouped AS (
			SELECT id,
			       SUM(rank) AS rank,
			       ARRAY_AGG(DISTINCT source) AS sources,
			       COALESCE(MAX(NULLIF(snippet, '')) FILTER (WHERE source <> 'abstract'), '') AS snippet,
			       COALESCE(MAX(NULLIF(snippet, '')) FILTER (WHERE source = 'abstract'), '') AS abstract_snippet
			FROM all_matches
			GROUP BY id
		)
		SELECT d.id, d.file_name, d.description, d.authors, d.venue,
		       d.pub_year, d.doi, d.collection, g.rank, g.sources, g.snippet,
		       g.abstract_snippet,
		       CASE WHEN g.abstract_snippet = '' THEN '' ELSE COALESCE(left(d.abstract, `+strconv.Itoa(abstractEdge)+`), '') END,
		       CASE WHEN g.abstract_snippet = '' THEN '' ELSE COALESCE(right(d.abstract, `+strconv.Itoa(abstractEdge)+`), '') END
		FROM grouped g
		JOIN documents d ON d.id = g.id
		ORDER BY g.rank DESC, d.created_at DESC
		LIMIT $3
	`, userID, query, limit, prefixTSQuery(query))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	hits := []SearchHit{}
	for rows.Next() {
		var h SearchHit
		var sources pq.StringArray
		var head, tail string
		if err := rows.Scan(&h.ID, &h.FileName, &h.Description, &h.Authors,
			&h.Venue, &h.PubYear, &h.DOI, &h.Collection, &h.Rank, &sources, &h.Snippet,
			&h.AbstractSnippet, &head, &tail); err != nil {
			return nil, err
		}
		h.MatchedIn = []string(sources)
		h.AbstractSnippet = elideExcerpt(h.AbstractSnippet, head, tail)
		hits = append(hits, h)
	}
	return hits, rows.Err()
}

// SearchLibraryMetadata is SearchLibrary over bibliographic metadata alone:
// it never reads notes, highlights or tags, so a hit carries no snippet and
// its rank owes nothing to them. The citation add-ins' keys search this way.
// Filtering SearchLibrary's results instead would rank by private text and
// return short pages once note-only hits were dropped.
func SearchLibraryMetadata(userID, query string, limit int) ([]SearchHit, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return []SearchHit{}, nil
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := DB.Query(`
		WITH q AS (SELECT websearch_to_tsquery('english', $2) AS tsq,
		                  websearch_to_tsquery('simple',  $2) AS tsq_simple)
		SELECT d.id, d.file_name, d.description, d.authors, d.venue,
		       d.pub_year, d.doi, d.collection,
		       ts_rank_cd(d.search_vector, q.tsq) +
		       ts_rank_cd(d.search_vector, q.tsq_simple) AS rank
		FROM documents d, q
		WHERE d.user_id = $1 AND d.deleted_at IS NULL
		  AND (d.search_vector @@ q.tsq OR d.search_vector @@ q.tsq_simple)
		ORDER BY rank DESC, d.created_at DESC
		LIMIT $3
	`, userID, query, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	hits := []SearchHit{}
	for rows.Next() {
		var h SearchHit
		if err := rows.Scan(&h.ID, &h.FileName, &h.Description, &h.Authors,
			&h.Venue, &h.PubYear, &h.DOI, &h.Collection, &h.Rank); err != nil {
			return nil, err
		}
		h.MatchedIn = []string{"metadata"}
		hits = append(hits, h)
	}
	return hits, rows.Err()
}

// CitableEntry is one paper as the citation panes search it locally:
// bibliographic fields only, never notes, highlights or tags.
type CitableEntry struct {
	ID          string `json:"id"`
	Description string `json:"description"`
	Authors     string `json:"authors"`
	Venue       string `json:"venue"`
	PubYear     string `json:"pub_year"`
	DOI         string `json:"doi"`
	// What the pane warns about before the paper is cited.
	PaperNotices
}

// CitableIndex returns up to limit of the user's papers, newest first, as
// the citation panes' local search index. The panes search it on every
// keystroke without a round trip, and match word prefixes, which full-text
// search does not.
func CitableIndex(userID string, limit int) ([]CitableEntry, error) {
	rows, err := DB.Query(`
		SELECT id, description, authors, venue, pub_year, doi, `+noticeColumns+`
		FROM documents
		WHERE user_id = $1 AND deleted_at IS NULL
		ORDER BY created_at DESC
		LIMIT $2
	`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []CitableEntry{}
	for rows.Next() {
		var e CitableEntry
		var f noticeFields
		if err := rows.Scan(append([]any{&e.ID, &e.Description, &e.Authors, &e.Venue, &e.PubYear, &e.DOI}, f.dest()...)...); err != nil {
			return nil, err
		}
		e.PaperNotices = f.notices()
		out = append(out, e)
	}
	return out, rows.Err()
}

// RecentDocuments returns the user's most recently added papers as search
// hits with no rank or snippet: bibliographic fields only.
func RecentDocuments(userID string, limit int) ([]SearchHit, error) {
	if limit <= 0 || limit > 200 {
		limit = 10
	}
	rows, err := DB.Query(`
		SELECT d.id, d.file_name, d.description, d.authors, d.venue,
		       d.pub_year, d.doi, d.collection
		FROM documents d
		WHERE d.user_id = $1 AND d.deleted_at IS NULL
		ORDER BY d.created_at DESC
		LIMIT $2
	`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	hits := []SearchHit{}
	for rows.Next() {
		var h SearchHit
		if err := rows.Scan(&h.ID, &h.FileName, &h.Description, &h.Authors,
			&h.Venue, &h.PubYear, &h.DOI, &h.Collection); err != nil {
			return nil, err
		}
		h.MatchedIn = []string{}
		hits = append(hits, h)
	}
	return hits, rows.Err()
}

// AnnotationHit is one note or highlight matching a library search. Unlike a
// SearchHit, which is a paper, it is the annotation itself: a paper with three
// matching highlights yields three of these, each with the paper it is on.
type AnnotationHit struct {
	// Kind is "note" (a paper's notes) or "highlight".
	Kind string `json:"kind"`
	// ID is the highlight's id, or the paper's for a note: a paper has one
	// notes document.
	ID            string `json:"id"`
	DocumentID    string `json:"document_id"`
	DocumentTitle string `json:"document_title"`
	Authors       string `json:"authors"`
	PubYear       string `json:"pub_year"`
	// Page is the highlight's 1-based page, 0 for a note.
	Page  int    `json:"page"`
	Color string `json:"color,omitempty"`
	// Snippet is the matching passage, marked up with [[hl]]…[[/hl]] as in
	// SearchHit.Snippet. For a highlight it is the highlighted text.
	Snippet string `json:"snippet"`
	// Comment is a highlight's own note, marked up the same way; "" when it
	// has none.
	Comment   string  `json:"comment,omitempty"`
	UpdatedAt string  `json:"updated_at"`
	Rank      float64 `json:"rank"`
}

// prefixTSQuery turns a query typed into the search box into a tsquery
// (simple configuration) that matches every word as a prefix: "kal filt"
// finds "Kalman filtering". Full-text search otherwise matches whole words
// only, which is not what a box that filters as you type promises.
//
// Only letters and digits survive, so the result carries no tsquery syntax
// of the reader's. Returns "" when nothing is left.
func prefixTSQuery(query string) string {
	words := strings.FieldsFunc(strings.ToLower(query), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	if len(words) > 8 {
		words = words[:8]
	}
	parts := make([]string, 0, len(words))
	for _, w := range words {
		parts = append(parts, w+":*")
	}
	return strings.Join(parts, " & ")
}

// SearchAnnotations finds the reader's own notes and highlights that match a
// query, one row per annotation, best first.
//
// A row matches on the query as a search engine would read it (stemmed,
// websearch syntax) or on its words as prefixes, so the results keep up with
// a query that is still being typed.
func SearchAnnotations(userID, query string, limit int) ([]AnnotationHit, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return []AnnotationHit{}, nil
	}
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	const headline = `'MaxWords=32, MinWords=12, ShortWord=2, MaxFragments=1, StartSel=[[hl]], StopSel=[[/hl]]'`
	rows, err := DB.Query(`
		WITH q AS (
			SELECT websearch_to_tsquery('english', $2) AS tsq,
			       CASE WHEN $3 = '' THEN NULL ELSE to_tsquery('simple', $3) END AS tsq_prefix
		),
		notes AS (
			SELECT 'note' AS kind, d.id::text AS id, d.id::text AS document_id,
			       COALESCE(NULLIF(d.description, ''), d.file_name) AS title,
			       d.authors, d.pub_year, 0 AS page, '' AS color,
			       CASE WHEN to_tsvector('english', n.markdown) @@ q.tsq
			            THEN ts_headline('english', n.markdown, q.tsq, `+headline+`)
			            ELSE ts_headline('simple', n.markdown, q.tsq_prefix, `+headline+`) END AS snippet,
			       '' AS comment,
			       n.updated_at,
			       ts_rank_cd(to_tsvector('english', n.markdown), q.tsq) +
			       COALESCE(ts_rank_cd(to_tsvector('simple', n.markdown), q.tsq_prefix), 0) AS rank
			FROM documents d
			JOIN document_notes n ON n.document_id = d.id, q
			WHERE d.user_id = $1 AND d.deleted_at IS NULL
			  AND n.markdown <> ''
			  AND (to_tsvector('english', n.markdown) @@ q.tsq
			       OR to_tsvector('simple', n.markdown) @@ q.tsq_prefix)
		),
		hls AS (
			SELECT 'highlight' AS kind, h.id::text AS id, d.id::text AS document_id,
			       COALESCE(NULLIF(d.description, ''), d.file_name) AS title,
			       d.authors, d.pub_year, h.page_number AS page, h.color,
			       CASE WHEN to_tsvector('english', h.selected_text) @@ q.tsq
			            THEN ts_headline('english', h.selected_text, q.tsq, `+headline+`)
			            ELSE ts_headline('simple', h.selected_text, q.tsq_prefix, `+headline+`) END AS snippet,
			       CASE WHEN h.note = '' THEN ''
			            WHEN to_tsvector('english', h.note) @@ q.tsq
			            THEN ts_headline('english', h.note, q.tsq, `+headline+`)
			            ELSE ts_headline('simple', h.note, q.tsq_prefix, `+headline+`) END AS comment,
			       COALESCE(h.updated_at, h.created_at, NOW()) AS updated_at,
			       ts_rank_cd(to_tsvector('english', h.selected_text || ' ' || h.note), q.tsq) +
			       COALESCE(ts_rank_cd(to_tsvector('simple', h.selected_text || ' ' || h.note), q.tsq_prefix), 0) AS rank
			FROM documents d
			JOIN highlights h ON h.document_id = d.id AND h.user_id = $1, q
			WHERE d.user_id = $1 AND d.deleted_at IS NULL
			  AND (to_tsvector('english', h.selected_text || ' ' || h.note) @@ q.tsq
			       OR to_tsvector('simple', h.selected_text || ' ' || h.note) @@ q.tsq_prefix)
		)
		SELECT kind, id, document_id, title, authors, pub_year, page, color,
		       snippet, comment, to_char(updated_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'), rank
		FROM (SELECT * FROM notes UNION ALL SELECT * FROM hls) a
		ORDER BY rank DESC, updated_at DESC
		LIMIT $4
	`, userID, query, prefixTSQuery(query), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []AnnotationHit{}
	for rows.Next() {
		var h AnnotationHit
		if err := rows.Scan(&h.Kind, &h.ID, &h.DocumentID, &h.DocumentTitle, &h.Authors,
			&h.PubYear, &h.Page, &h.Color, &h.Snippet, &h.Comment, &h.UpdatedAt, &h.Rank); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}
