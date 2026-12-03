// Package dblpidx builds and queries a local, offline copy of the DBLP
// computer-science bibliography.
//
// The index is a single read-only SQLite file built from the monthly dblp.xml.gz
// dump. It stands in for the dblp.org search and .bib HTTP endpoints: nothing in
// this package talks to the network.
//
// Layout of the index directory (which may be a network share):
//
//	current.json          manifest naming the live index file
//	dblp-<version>.sqlite the index itself, immutable once published
//
// Readers open the file with immutable=1, which disables SQLite's locking and
// change detection — the reason a new build is published under a new name and
// picked up via the manifest rather than written over the file in place.
package dblpidx

// SchemaVersion is the on-disk layout version. Bump it whenever the schema or
// the IndexKey normalization changes: Store refuses to open an index whose
// schema_version does not match, so a stale file is ignored rather than
// silently queried with the wrong normalization.
const SchemaVersion = 2

// minReadableSchema is the oldest layout a reader still opens. A version-1 file
// lacks records_terms, so it answers exact title matches only (see
// Index.hasTerms) until it is rebuilt under the current version.
const minReadableSchema = 1

// schemaSQL is the DDL for a freshly built index.
//
// records holds every publication record plus the proceedings records that
// conference papers point at through crossref. Proceedings are not denormalized
// into the papers that reference them: booktitle/publisher/series are resolved
// with a second keyed lookup when a single record is rendered as BibTeX, which
// keeps ~4M inproceedings rows from each carrying a copy of their venue title.
//
// records_fts is an external-content FTS5 table over title_norm. It is
// populated in one pass after the records are loaded (see Build).
const schemaSQL = `
CREATE TABLE meta (
	name  TEXT PRIMARY KEY,
	value TEXT NOT NULL
);

CREATE TABLE records (
	id         INTEGER PRIMARY KEY,
	key        TEXT NOT NULL,
	title      TEXT NOT NULL,
	title_norm TEXT NOT NULL,
	authors    TEXT NOT NULL DEFAULT '',
	editors    TEXT NOT NULL DEFAULT '',
	year       TEXT NOT NULL DEFAULT '',
	type       TEXT NOT NULL DEFAULT '',
	entry      TEXT NOT NULL DEFAULT '',
	journal    TEXT NOT NULL DEFAULT '',
	booktitle  TEXT NOT NULL DEFAULT '',
	pages      TEXT NOT NULL DEFAULT '',
	volume     TEXT NOT NULL DEFAULT '',
	number     TEXT NOT NULL DEFAULT '',
	publisher  TEXT NOT NULL DEFAULT '',
	series     TEXT NOT NULL DEFAULT '',
	school     TEXT NOT NULL DEFAULT '',
	isbn       TEXT NOT NULL DEFAULT '',
	doi        TEXT NOT NULL DEFAULT '',
	url        TEXT NOT NULL DEFAULT '',
	crossref   TEXT NOT NULL DEFAULT ''
);
`

// indexSQL is applied after the bulk load. Building the indexes last is
// markedly faster than maintaining them across 8.7M inserts.
const indexSQL = `
-- Deliberately not UNIQUE: the dump is the authority on its own keys, and a
-- duplicate one (rare, but it has happened upstream) must not fail a monthly
-- rebuild. Lookup takes the first row for a key.
CREATE INDEX records_key ON records(key);
CREATE INDEX records_title_norm ON records(title_norm);

CREATE VIRTUAL TABLE records_fts USING fts5(
	title_norm,
	content='records',
	content_rowid='id',
	tokenize='unicode61 remove_diacritics 2'
);
INSERT INTO records_fts(rowid, title_norm) SELECT id, title_norm FROM records;
INSERT INTO records_fts(records_fts) VALUES('optimize');

-- Each indexed term's document frequency, so a search can cost out its tokens
-- before running: see Index.distinctiveMatch. It is materialized rather than
-- read through an fts5vocab view because fts5vocab counts a term's documents by
-- walking its whole posting list — millions of entries for "of" or "learning",
-- paid on every lookup. Here that walk happens once, at build time.
CREATE VIRTUAL TABLE temp.records_vocab USING fts5vocab(main, records_fts, 'row');
CREATE TABLE records_terms (
	term TEXT PRIMARY KEY,
	docs INTEGER NOT NULL
) WITHOUT ROWID;
INSERT INTO records_terms(term, docs) SELECT term, doc FROM temp.records_vocab;
DROP TABLE temp.records_vocab;
`
