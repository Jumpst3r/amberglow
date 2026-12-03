package dblpidx

import (
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"

	_ "modernc.org/sqlite"
)

// ErrNotFound is returned by Lookup when no record carries the given key.
var ErrNotFound = errors.New("dblpidx: record not found")

const (
	// maxMatchTokens caps how many title tokens a search costs out. Long titles
	// gain nothing from ANDing every word and cost more to evaluate.
	maxMatchTokens = 12

	// maxDistinctiveTokens is how many of them end up in the MATCH expression.
	// The expression requires two of them (see pairwiseMatch), so this is also
	// what bounds its size: five tokens make ten pairs.
	maxDistinctiveTokens = 5

	// commonTermFraction: a token carried by more than 1/20th of the corpus is
	// too common to be worth matching on.
	commonTermFraction = 20

	// minDocFreqCap is the floor under that fraction.
	minDocFreqCap = 1000

	// matchPostingBudget caps the postings the full-text pass may scan, summed
	// over its tokens. Tokens go in rarest first, so the budget is spent on the
	// words that identify a paper; a word carried by tens of thousands of
	// records adds little to bm25's ranking but costs in proportion to its
	// postings list, and on a network-mounted index every one of those is a
	// page read. The two rarest tokens are taken regardless (see
	// distinctiveMatch), so a title of middling-frequency words is still
	// searched.
	matchPostingBudget = 50_000
)

// Index is a read-only handle on one built index file.
type Index struct {
	db      *sql.DB
	path    string
	version string
	records int64
	// hasTerms is false on a file built before records_terms existed. Such an
	// index has no cheap way to cost out tokens, so Search skips the full-text
	// pass on it rather than pay for fts5vocab.
	hasTerms bool
}

// OpenIndex opens an index file read-only. The file is assumed immutable: the
// immutable=1 flag turns off SQLite's locking and change detection, which is
// what makes reads over a network file system safe (and is why a new build is
// published under a new name instead of overwriting this one).
func OpenIndex(path string) (*Index, error) {
	dsn := "file:" + url.PathEscape(path) +
		"?mode=ro&immutable=1" +
		"&_pragma=cache_size(-65536)" + // 64 MiB page cache: keeps btree interior pages off the network mount
		"&_pragma=query_only(1)"

	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open index %s: %w", path, err)
	}

	ix := &Index{db: db, path: path}
	if err := ix.readMeta(); err != nil {
		db.Close()
		return nil, err
	}
	return ix, nil
}

// readMeta loads and validates the index's own description of itself. A file
// written by a different schema version is rejected rather than queried, since
// the IndexKey normalization it was built with may no longer match this build's.
func (ix *Index) readMeta() error {
	rows, err := ix.db.Query(`SELECT name, value FROM meta`)
	if err != nil {
		return fmt.Errorf("read index meta from %s: %w", ix.path, err)
	}
	defer rows.Close()

	meta := map[string]string{}
	for rows.Next() {
		var name, value string
		if err := rows.Scan(&name, &value); err != nil {
			return fmt.Errorf("scan index meta: %w", err)
		}
		meta[name] = value
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("read index meta: %w", err)
	}

	schema, err := strconv.Atoi(meta["schema_version"])
	if err != nil || schema < minReadableSchema || schema > SchemaVersion {
		return fmt.Errorf("index %s has schema version %q, want %d..%d",
			ix.path, meta["schema_version"], minReadableSchema, SchemaVersion)
	}
	ix.hasTerms = schema >= 2
	ix.version = meta["version"]
	ix.records, _ = strconv.ParseInt(meta["records"], 10, 64)
	return nil
}

// Version is the build version of this index (the dump it was made from).
func (ix *Index) Version() string { return ix.version }

// Records is the number of publication records in this index.
func (ix *Index) Records() int64 { return ix.records }

// Path is the file this index was opened from.
func (ix *Index) Path() string { return ix.path }

// Close releases the underlying handle.
func (ix *Index) Close() error { return ix.db.Close() }

const searchColumns = `r.key, r.title, r.authors, r.year, r.type`

// Search returns up to limit candidate records for a title, best first.
//
// The cheap pass runs first: an exact match on the folded title, one indexed
// lookup, which is what a title read cleanly off a PDF hits. Only when that
// finds nothing does the FTS5 bm25 pass run, and it is deliberately
// recall-oriented — the caller (rag.BestDblpMatchDetailed) applies the real
// precision gate, comparing titles and author lists.
func (ix *Index) Search(title string, limit int) ([]Record, error) {
	key := IndexKey(title)
	if key == "" || limit <= 0 {
		return nil, nil
	}

	out := make([]Record, 0, limit)
	seen := make(map[string]bool, limit)

	add := func(recs []Record) {
		for _, r := range recs {
			if len(out) >= limit || seen[r.Key] {
				continue
			}
			seen[r.Key] = true
			out = append(out, r)
		}
	}

	exact, err := ix.queryRecords(
		`SELECT `+searchColumns+` FROM records r WHERE r.title_norm = ? LIMIT ?`, key, limit)
	if err != nil {
		return nil, err
	}
	add(exact)
	// An exact title match is not just the best candidate, it is the answer:
	// the rows sharing that folded title are the preprint and published
	// versions of the same paper, which is precisely the set the caller's
	// selection rules are there to choose between. Running the fuzzy pass on
	// top would only add worse candidates, at the cost of the one query in
	// this package that touches large postings lists.
	if len(out) > 0 || !ix.hasTerms {
		return out, nil
	}

	match, err := ix.distinctiveMatch(key)
	if err != nil {
		return nil, err
	}
	if match == "" {
		return out, nil
	}
	// Rank inside the subquery and join only the survivors. Joining first and
	// ordering after makes SQLite fetch every matched row out of the records
	// table before it can sort them — tens of thousands of random reads into a
	// multi-gigabyte file, for twenty rows of output.
	//
	// The MATCH operand has to be the FTS table's own name: SQLite resolves an
	// alias there as a column and fails.
	hits, err := ix.queryRecords(
		`SELECT `+searchColumns+` FROM records r JOIN (
			SELECT rowid FROM records_fts WHERE records_fts MATCH ?
			ORDER BY bm25(records_fts) LIMIT ?
		 ) hit ON r.id = hit.rowid`, match, limit)
	if err != nil {
		return nil, err
	}
	add(hits)
	return out, nil
}

// distinctiveMatch builds the FTS5 expression for the full-text pass: any two
// of the rarest tokens of the title (see pairwiseMatch), left to bm25 to rank.
//
// Not all of them ANDed, because the rarest token of a title is both the most
// identifying and the most likely to be the one that is wrong — a ligature the
// reader spelled out ("AEPIC" for "ÆPIC"), a word the PDF extractor mangled.
// Requiring it rules out the very record being looked for; requiring any two
// survives one bad token, and the caller's title and author comparison throws
// out anything that is merely adjacent.
//
// Tokens are filtered and budgeted before they go in. Ones the index has never
// seen contribute nothing but cost; ones carried by a large fraction of the
// corpus ("using", "system") drag in huge postings lists for almost no signal.
func (ix *Index) distinctiveMatch(key string) (string, error) {
	tokens := strings.Fields(key)
	if len(tokens) == 0 {
		return "", nil
	}
	if len(tokens) > maxMatchTokens {
		tokens = tokens[:maxMatchTokens]
	}

	type scored struct {
		token string
		docs  int64
	}
	seen := make(map[string]bool, len(tokens))
	args := make([]any, 0, len(tokens))
	for _, t := range tokens {
		if !seen[t] {
			seen[t] = true
			args = append(args, t)
		}
	}

	// One keyed read per token, in a single statement. A token absent from
	// records_terms is not in the corpus at all and could only cost postings.
	rows, err := ix.db.Query(
		`SELECT term, docs FROM records_terms WHERE term IN (?`+strings.Repeat(",?", len(args)-1)+`)`, args...)
	if err != nil {
		return "", fmt.Errorf("dblpidx term frequencies: %w", err)
	}
	defer rows.Close()
	var known []scored
	for rows.Next() {
		var k scored
		if err := rows.Scan(&k.token, &k.docs); err != nil {
			return "", fmt.Errorf("dblpidx scan term frequency: %w", err)
		}
		if k.docs <= ix.maxDocFreq() {
			known = append(known, k)
		}
	}
	if err := rows.Err(); err != nil {
		return "", fmt.Errorf("dblpidx term frequencies: %w", err)
	}

	// A title whose distinctive tokens nearly all vanished is not a near miss,
	// it is a different title.
	if len(known) < minSurvivingTokens(len(seen)) {
		return "", nil
	}

	sort.Slice(known, func(i, j int) bool {
		if known[i].docs != known[j].docs {
			return known[i].docs < known[j].docs
		}
		return known[i].token < known[j].token
	})

	var (
		quoted   []string
		postings int64
	)
	for _, k := range known {
		// Always take the two rarest, so a title made entirely of
		// middling-frequency words still gets searched.
		if len(quoted) >= 2 && (postings+k.docs > matchPostingBudget || len(quoted) >= maxDistinctiveTokens) {
			break
		}
		postings += k.docs
		// IndexKey output is letters, digits and single spaces, so quoting is
		// enough to keep FTS5 operators (NEAR, OR, *, ^) out of the expression.
		quoted = append(quoted, `"`+k.token+`"`)
	}
	return pairwiseMatch(quoted), nil
}

// pairwiseMatch turns quoted tokens into an FTS5 expression matching any
// record that carries at least two of them: ("a" "b") OR ("a" "c") OR …
//
// Two, because a single shared rare word is not a near miss but a different
// paper, and because it is what keeps the pass cheap. bm25 has to read a row's
// size before it can score it, and ORing the tokens one by one hands it every
// row carrying any of them — tens of thousands of random reads on a network
// mount, for twenty rows of output. Rows sharing two rare words are a handful.
// Pairs rather than one AND over all of them still tolerate the one word the
// extractor got wrong.
func pairwiseMatch(quoted []string) string {
	if len(quoted) < 2 {
		return strings.Join(quoted, "")
	}
	var pairs []string
	for i := range quoted {
		for j := i + 1; j < len(quoted); j++ {
			pairs = append(pairs, "("+quoted[i]+" "+quoted[j]+")")
		}
	}
	return strings.Join(pairs, " OR ")
}

// minSurvivingTokens is how many of a title's tokens must be known and
// distinctive for the full-text pass to run at all.
func minSurvivingTokens(tokens int) int {
	if tokens < 2 {
		return tokens
	}
	return 2
}

// maxDocFreq is the point past which a token is too common to be worth
// requiring. The floor keeps the rule inert on a small index, where every term
// is a large fraction of the corpus.
func (ix *Index) maxDocFreq() int64 {
	if f := ix.records / commonTermFraction; f > minDocFreqCap {
		return f
	}
	return minDocFreqCap
}

// queryRecords runs a query selecting searchColumns and scans the rows.
func (ix *Index) queryRecords(query string, args ...any) ([]Record, error) {
	rows, err := ix.db.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("dblpidx search: %w", err)
	}
	defer rows.Close()

	var out []Record
	for rows.Next() {
		var r Record
		var authors string
		if err := rows.Scan(&r.Key, &r.Title, &authors, &r.Year, &r.Type); err != nil {
			return nil, fmt.Errorf("dblpidx scan: %w", err)
		}
		r.Authors = splitNames(authors)
		out = append(out, r)
	}
	return out, rows.Err()
}

const lookupColumns = `key, title, authors, editors, year, type, entry, journal, booktitle,
	pages, volume, number, publisher, series, school, isbn, doi, url, crossref`

// Lookup returns the full record for a DBLP key, with the crossref'd
// proceedings record merged in. It returns ErrNotFound if the key is unknown —
// which for a key stored months ago means the record was merged or withdrawn
// upstream, not that the index is broken.
func (ix *Index) Lookup(key string) (*Record, error) {
	rec, err := ix.lookupRow(key)
	if err != nil {
		return nil, err
	}
	if rec.Crossref == "" {
		return rec, nil
	}

	// A conference paper's venue lives on the proceedings record it points at:
	// its own <booktitle> is only the short venue tag ("KDD"), while the BibTeX
	// booktitle is the full proceedings title. Missing proceedings (a dangling
	// crossref) leave the paper's own fields in place rather than failing.
	proc, err := ix.lookupRow(rec.Crossref)
	if err != nil {
		return rec, nil //nolint:nilerr // a dangling crossref is not a lookup failure
	}
	if proc.Title != "" {
		rec.Booktitle = proc.Title
	}
	if rec.Publisher == "" {
		rec.Publisher = proc.Publisher
	}
	if rec.Series == "" {
		rec.Series = proc.Series
	}
	if rec.Volume == "" {
		rec.Volume = proc.Volume
	}
	if rec.ISBN == "" {
		rec.ISBN = proc.ISBN
	}
	if len(rec.Editors) == 0 {
		rec.Editors = proc.Editors
	}
	return rec, nil
}

// lookupRow reads a single record without resolving its crossref.
func (ix *Index) lookupRow(key string) (*Record, error) {
	var r Record
	var authors, editors string
	err := ix.db.QueryRow(`SELECT `+lookupColumns+` FROM records WHERE key = ? LIMIT 1`, key).Scan(
		&r.Key, &r.Title, &authors, &editors, &r.Year, &r.Type, &r.Entry, &r.Journal, &r.Booktitle,
		&r.Pages, &r.Volume, &r.Number, &r.Publisher, &r.Series, &r.School, &r.ISBN, &r.DOI, &r.URL, &r.Crossref)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("%w: %s", ErrNotFound, key)
	}
	if err != nil {
		return nil, fmt.Errorf("dblpidx lookup %s: %w", key, err)
	}
	r.Authors = splitNames(authors)
	r.Editors = splitNames(editors)
	return &r, nil
}
