package dblpidx

import (
	"compress/gzip"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"hash/fnv"
	"io"
	"net/url"
	"os"
	"strconv"
	"time"
)

// BrowserSchemaVersion is the layout of the browser copy of the index (see
// BuildBrowser). The offline edition refuses a file of another version, so
// bump it whenever browserSchemaSQL or TitleHash changes.
const BrowserSchemaVersion = 1

// browserTypeCodes spell the publication classes (Record.Type) with one
// letter in the browser copy; they repeat on every row. A class missing here
// is stored as it is. offline/dblp/match.ts decodes them.
var browserTypeCodes = map[string]string{
	"Conference and Workshop Papers":  "c",
	"Journal Articles":                "j",
	"Informal and Other Publications": "i",
	"Parts in Books or Collections":   "p",
	"Books and Theses":                "b",
	"Editorship":                      "e",
	"Data and Artifacts":              "d",
}

// browserHashBits keeps TitleHash within JavaScript's exact integer range, so
// the browser computes and compares it as a plain number.
const browserHashBits = 53

// TitleHash is the browser index's lookup key for a title: FNV-1a over the
// UTF-8 bytes of IndexKey(title), cut to 53 bits. The browser repeats the
// computation (offline/dblp/match.ts) and checks every hit's own IndexKey, so
// a collision costs a wasted row read, never a wrong match.
func TitleHash(title string) int64 {
	return titleHashOfKey(IndexKey(title))
}

func titleHashOfKey(key string) int64 {
	if key == "" {
		return 0
	}
	h := fnv.New64a()
	h.Write([]byte(key))
	return int64(h.Sum64() & (1<<browserHashBits - 1))
}

// browserSchemaSQL is the browser copy: every field a match and its BibTeX
// need, and nothing for full-text search. records_fts, records_terms and the
// two text indexes are most of the server index's size; here a title is found
// by an integer hash of its folded form, and the few hundred thousand
// proceedings records a conference paper's crossref points at are looked up by
// key in a table of their own. Two columns are stored compactly, as
// match.ts decodes them: the publication class as a letter
// (browserTypeCodes), and url left empty when it is the DOI's resolver link,
// which resolveLinks makes it whenever there is a DOI. The server copy is
// unchanged.
const browserSchemaSQL = `
CREATE TABLE meta (
	name  TEXT PRIMARY KEY,
	value TEXT NOT NULL
);

CREATE TABLE records (
	title_hash INTEGER NOT NULL,
	key        TEXT NOT NULL,
	title      TEXT NOT NULL,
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

CREATE TABLE proceedings (
	key       TEXT PRIMARY KEY,
	title     TEXT NOT NULL,
	editors   TEXT NOT NULL DEFAULT '',
	publisher TEXT NOT NULL DEFAULT '',
	series    TEXT NOT NULL DEFAULT '',
	volume    TEXT NOT NULL DEFAULT '',
	isbn      TEXT NOT NULL DEFAULT ''
) WITHOUT ROWID;
`

// BrowserShards is how many files the browser copy is split into. The
// browser's SQLite file store cannot hold a file of 2 GiB or more, and the
// whole copy is larger, so records are spread over shards by title hash
// (title_hash % BrowserShards); shard 0 also holds the proceedings table.
// Each shard is also its own, separately retried download.
const BrowserShards = 4

// BrowserStats reports what BuildBrowser produced.
type BrowserStats struct {
	Records     int64
	Proceedings int64
	Elapsed     time.Duration
}

// BrowserShardPath names shard i of a browser copy whose files share prefix.
func BrowserShardPath(prefix string, i int) string {
	return prefix + "-" + strconv.Itoa(i) + ".sqlite"
}

type browserShard struct {
	db                *sql.DB
	tx                *sql.Tx
	insertRecord      *sql.Stmt
	insertProceedings *sql.Stmt
}

func openBrowserShard(ctx context.Context, path string, i int) (*browserShard, error) {
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		if err := os.Remove(path + suffix); err != nil && !os.IsNotExist(err) {
			return nil, fmt.Errorf("remove stale browser index %s%s: %w", path, suffix, err)
		}
	}
	dsn := "file:" + url.PathEscape(path) +
		"?_pragma=journal_mode(off)" +
		"&_pragma=synchronous(off)" +
		"&_pragma=locking_mode(exclusive)" +
		"&_pragma=cache_size(-65536)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("create browser index %s: %w", path, err)
	}
	db.SetMaxOpenConns(1)
	sh := &browserShard{db: db}
	if _, err := db.ExecContext(ctx, browserSchemaSQL); err != nil {
		db.Close()
		return nil, fmt.Errorf("create browser schema: %w", err)
	}
	if sh.tx, err = db.BeginTx(ctx, nil); err != nil {
		db.Close()
		return nil, err
	}
	if sh.insertRecord, err = sh.tx.PrepareContext(ctx, `INSERT INTO records
		(title_hash, key, title, authors, editors, year, type, entry, journal, booktitle,
		 pages, volume, number, publisher, series, school, isbn, doi, url, crossref)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`); err != nil {
		sh.close()
		return nil, err
	}
	if i == 0 {
		if sh.insertProceedings, err = sh.tx.PrepareContext(ctx, `INSERT OR IGNORE INTO proceedings
			(key, title, editors, publisher, series, volume, isbn) VALUES (?,?,?,?,?,?,?)`); err != nil {
			sh.close()
			return nil, err
		}
	}
	return sh, nil
}

func (sh *browserShard) close() {
	if sh.tx != nil {
		sh.tx.Rollback()
	}
	sh.db.Close()
}

// BuildBrowser writes the browser copy of the index at srcPath as
// BrowserShards files, BrowserShardPath(prefix, i). The source is read once.
func BuildBrowser(ctx context.Context, srcPath, prefix string) (*BrowserStats, error) {
	start := time.Now()
	src, err := OpenIndex(srcPath)
	if err != nil {
		return nil, err
	}
	defer src.Close()

	shards := make([]*browserShard, BrowserShards)
	defer func() {
		for _, sh := range shards {
			if sh != nil {
				sh.close()
			}
		}
	}()
	for i := range shards {
		if shards[i], err = openBrowserShard(ctx, BrowserShardPath(prefix, i), i); err != nil {
			return nil, err
		}
	}

	stats := &BrowserStats{}
	rows, err := src.db.QueryContext(ctx, `SELECT title_norm, `+lookupColumns+` FROM records ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("read index: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		if stats.Records%10_000 == 0 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		var norm, key, title, authors, editors, year, typ, entry, journal, booktitle string
		var pages, volume, number, publisher, series, school, isbn, doi, link, crossref string
		if err := rows.Scan(&norm, &key, &title, &authors, &editors, &year, &typ, &entry, &journal, &booktitle,
			&pages, &volume, &number, &publisher, &series, &school, &isbn, &doi, &link, &crossref); err != nil {
			return nil, fmt.Errorf("scan index: %w", err)
		}
		if code, ok := browserTypeCodes[typ]; ok {
			typ = code
		}
		if doi != "" && link == doiPrefix+doi {
			link = ""
		}
		hash := titleHashOfKey(norm)
		sh := shards[hash%BrowserShards]
		if _, err := sh.insertRecord.ExecContext(ctx, hash, key, title, authors, editors, year, typ, entry,
			journal, booktitle, pages, volume, number, publisher, series, school, isbn, doi, link, crossref); err != nil {
			return nil, fmt.Errorf("insert %s: %w", key, err)
		}
		stats.Records++
		if entry == "proceedings" {
			if _, err := shards[0].insertProceedings.ExecContext(ctx, key, title, editors, publisher, series, volume, isbn); err != nil {
				return nil, fmt.Errorf("insert proceedings %s: %w", key, err)
			}
			stats.Proceedings++
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read index: %w", err)
	}

	for i, sh := range shards {
		if err := sh.tx.Commit(); err != nil {
			return nil, fmt.Errorf("commit browser shard %d: %w", i, err)
		}
		sh.tx = nil
		if _, err := sh.db.ExecContext(ctx, `CREATE INDEX records_title_hash ON records(title_hash)`); err != nil {
			return nil, fmt.Errorf("index browser shard %d: %w", i, err)
		}
		meta := map[string]string{
			"schema_version": strconv.Itoa(BrowserSchemaVersion),
			"version":        src.Version(),
			"records":        strconv.FormatInt(stats.Records, 10),
			"shard":          strconv.Itoa(i),
			"shards":         strconv.Itoa(BrowserShards),
			"built_at":       time.Now().UTC().Format(time.RFC3339),
		}
		for name, value := range meta {
			if _, err := sh.db.ExecContext(ctx, `INSERT INTO meta(name, value) VALUES (?, ?)`, name, value); err != nil {
				return nil, fmt.Errorf("write browser meta %s: %w", name, err)
			}
		}
	}
	stats.Elapsed = time.Since(start)
	return stats, nil
}

// GzipFile compresses src into dst (through a temporary name, so a reader
// never sees a partial file) and returns the compressed size and its SHA-256.
func GzipFile(src, dst string) (int64, string, error) {
	in, err := os.Open(src)
	if err != nil {
		return 0, "", err
	}
	defer in.Close()
	tmp := dst + ".tmp"
	out, err := os.Create(tmp)
	if err != nil {
		return 0, "", fmt.Errorf("create %s: %w", tmp, err)
	}
	fail := func(err error) (int64, string, error) {
		out.Close()
		os.Remove(tmp)
		return 0, "", err
	}
	sum := sha256.New()
	counter := &countingWriter{w: io.MultiWriter(out, sum)}
	gz, err := gzip.NewWriterLevel(counter, gzip.BestCompression)
	if err != nil {
		return fail(err)
	}
	if _, err := io.Copy(gz, in); err != nil {
		return fail(fmt.Errorf("compress %s: %w", src, err))
	}
	if err := gz.Close(); err != nil {
		return fail(err)
	}
	if err := out.Sync(); err != nil {
		return fail(err)
	}
	if err := out.Close(); err != nil {
		os.Remove(tmp)
		return 0, "", err
	}
	if err := os.Rename(tmp, dst); err != nil {
		os.Remove(tmp)
		return 0, "", err
	}
	return counter.n, hex.EncodeToString(sum.Sum(nil)), nil
}

type countingWriter struct {
	w io.Writer
	n int64
}

func (c *countingWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}
