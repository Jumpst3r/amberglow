package dblpidx

import (
	"context"
	"database/sql"
	"encoding/xml"
	"fmt"
	"io"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"golang.org/x/text/encoding/charmap"
)

// batchSize is how many records go into one transaction during a build. Large
// enough that commit overhead disappears, small enough that a failure does not
// throw away much work.
const batchSize = 200_000

// doiPrefix is the ee URL form DBLP uses for DOIs.
const doiPrefix = "https://doi.org/"

// BuildStats reports what a build produced.
type BuildStats struct {
	Records int64
	Skipped int64
	Elapsed time.Duration
}

// Build streams a decompressed dblp.xml into a new index file at dbPath.
//
// The XML is never materialized: the caller passes the gzip reader straight
// through, and records are inserted as they are parsed, so a build needs only
// room for the finished index rather than for the ~5 GB dump as well.
//
// version identifies the dump this index was built from and is written into the
// index's meta table. progress, if non-nil, is called periodically with the
// number of records inserted so far.
func Build(ctx context.Context, r io.Reader, dbPath, version string, progress func(int64)) (*BuildStats, error) {
	start := time.Now()

	// A partial file from a failed earlier run would be opened and appended to.
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if err := os.Remove(dbPath + suffix); err != nil && !os.IsNotExist(err) {
			return nil, fmt.Errorf("remove stale index %s%s: %w", dbPath, suffix, err)
		}
	}

	// Write-side pragmas: no journal and no fsync, because a failed build is
	// discarded rather than recovered, and the file is only published once it
	// is complete.
	dsn := "file:" + url.PathEscape(dbPath) +
		"?_pragma=journal_mode(off)" +
		"&_pragma=synchronous(off)" +
		"&_pragma=locking_mode(exclusive)" +
		"&_pragma=cache_size(-262144)" // 256 MiB

	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("create index %s: %w", dbPath, err)
	}
	defer db.Close()
	// The build is a single writer; more connections would each get their own
	// (exclusively locked) handle.
	db.SetMaxOpenConns(1)

	if _, err := db.ExecContext(ctx, schemaSQL); err != nil {
		return nil, fmt.Errorf("create schema: %w", err)
	}

	stats, err := loadRecords(ctx, db, r, progress)
	if err != nil {
		return nil, err
	}

	if _, err := db.ExecContext(ctx, indexSQL); err != nil {
		return nil, fmt.Errorf("build indexes: %w", err)
	}

	// A bounded ANALYZE is enough for the planner to prefer records_title_norm
	// over a scan, and unlike a full one it does not re-read every row.
	if _, err := db.ExecContext(ctx, `PRAGMA analysis_limit=1000; ANALYZE;`); err != nil {
		return nil, fmt.Errorf("analyze: %w", err)
	}

	stats.Elapsed = time.Since(start)
	meta := map[string]string{
		"schema_version": strconv.Itoa(SchemaVersion),
		"version":        version,
		"records":        strconv.FormatInt(stats.Records, 10),
		"built_at":       time.Now().UTC().Format(time.RFC3339),
	}
	for name, value := range meta {
		if _, err := db.ExecContext(ctx, `INSERT INTO meta(name, value) VALUES (?, ?)`, name, value); err != nil {
			return nil, fmt.Errorf("write meta %s: %w", name, err)
		}
	}
	return stats, nil
}

const insertSQL = `INSERT INTO records
	(key, title, title_norm, authors, editors, year, type, entry, journal, booktitle,
	 pages, volume, number, publisher, series, school, isbn, doi, url, crossref)
	VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`

// loadRecords parses the dump and inserts every publication record.
func loadRecords(ctx context.Context, db *sql.DB, r io.Reader, progress func(int64)) (*BuildStats, error) {
	d := xml.NewDecoder(r)
	// dblp.xml relies on the ~70 HTML4 named entities its DTD declares
	// (&auml;, &szlig;, …). Without this the decoder stops at the first one.
	d.Entity = xml.HTMLEntity
	d.CharsetReader = charsetReader

	stats := &BuildStats{}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin: %w", err)
	}
	stmt, err := tx.PrepareContext(ctx, insertSQL)
	if err != nil {
		tx.Rollback()
		return nil, fmt.Errorf("prepare insert: %w", err)
	}
	defer func() {
		if tx != nil {
			tx.Rollback()
		}
	}()

	for {
		if stats.Records%10_000 == 0 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}

		tok, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("parse dblp.xml at byte %d: %w", d.InputOffset(), err)
		}
		se, ok := tok.(xml.StartElement)
		if !ok || se.Name.Local == "dblp" {
			continue
		}

		rec, keep, err := parseRecord(d, se)
		if err != nil {
			return nil, fmt.Errorf("parse record at byte %d: %w", d.InputOffset(), err)
		}
		if !keep {
			stats.Skipped++
			continue
		}

		if _, err := stmt.ExecContext(ctx,
			rec.Key, rec.Title, IndexKey(rec.Title), joinNames(rec.Authors), joinNames(rec.Editors),
			rec.Year, rec.Type, rec.Entry, rec.Journal, rec.Booktitle, rec.Pages, rec.Volume,
			rec.Number, rec.Publisher, rec.Series, rec.School, rec.ISBN, rec.DOI, rec.URL, rec.Crossref,
		); err != nil {
			return nil, fmt.Errorf("insert %s: %w", rec.Key, err)
		}
		stats.Records++

		if stats.Records%batchSize == 0 {
			if err := stmt.Close(); err != nil {
				return nil, fmt.Errorf("close insert: %w", err)
			}
			if err := tx.Commit(); err != nil {
				return nil, fmt.Errorf("commit at %d records: %w", stats.Records, err)
			}
			if progress != nil {
				progress(stats.Records)
			}
			if tx, err = db.BeginTx(ctx, nil); err != nil {
				return nil, fmt.Errorf("begin: %w", err)
			}
			if stmt, err = tx.PrepareContext(ctx, insertSQL); err != nil {
				return nil, fmt.Errorf("prepare insert: %w", err)
			}
		}
	}

	if err := stmt.Close(); err != nil {
		return nil, fmt.Errorf("close insert: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("final commit: %w", err)
	}
	tx = nil
	if progress != nil {
		progress(stats.Records)
	}
	return stats, nil
}

// charsetReader decodes the character encoding dblp.xml declares. The dump is
// ISO-8859-1: accented characters appear both as the DTD's named entities
// (&auml;) and as raw high bytes, and without this the decoder refuses the file
// at its XML declaration.
func charsetReader(charset string, input io.Reader) (io.Reader, error) {
	switch strings.ToLower(charset) {
	case "iso-8859-1", "latin1", "iso_8859-1", "us-ascii", "ascii":
		return charmap.ISO8859_1.NewDecoder().Reader(input), nil
	case "utf-8", "utf8", "":
		return input, nil
	}
	return nil, fmt.Errorf("unsupported dblp.xml charset %q", charset)
}

// parseRecord consumes one dblp.xml record element and returns it. keep is
// false for elements the index does not carry — person homepages (<www>, over
// 4M of the ~13M elements in the dump) and anything without a key and a title.
func parseRecord(d *xml.Decoder, se xml.StartElement) (rec Record, keep bool, err error) {
	var publtype string
	for _, a := range se.Attr {
		switch a.Name.Local {
		case "key":
			rec.Key = a.Value
		case "publtype":
			publtype = a.Value
		}
	}

	if _, indexed := dblpTypes[se.Name.Local]; !indexed {
		return rec, false, d.Skip()
	}

	var ees []string
	for {
		tok, err := d.Token()
		if err != nil {
			return rec, false, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			// elementText consumes the child through its own EndElement, so
			// every StartElement seen here is a direct child of the record and
			// every EndElement is the record's own.
			text, err := elementText(d, t)
			if err != nil {
				return rec, false, err
			}
			switch t.Name.Local {
			case "author":
				rec.Authors = append(rec.Authors, text)
			case "editor":
				rec.Editors = append(rec.Editors, text)
			case "title":
				rec.Title = text
			case "booktitle":
				rec.Booktitle = text
			case "journal":
				rec.Journal = text
			case "pages":
				rec.Pages = text
			case "year":
				rec.Year = text
			case "volume":
				rec.Volume = text
			case "number":
				rec.Number = text
			case "publisher":
				rec.Publisher = text
			case "series":
				rec.Series = text
			case "school":
				rec.School = text
			case "isbn":
				rec.ISBN = text
			case "crossref":
				rec.Crossref = text
			case "ee":
				if text != "" {
					ees = append(ees, text)
				}
			}
		case xml.EndElement:
			if t.Name.Local == se.Name.Local {
				rec.DOI, rec.URL = resolveLinks(ees)
				class, entry, ok := classify(se.Name.Local, publtype, rec.Journal)
				if !ok || rec.Key == "" || rec.Title == "" {
					return rec, false, nil
				}
				rec.Type, rec.Entry = class, entry
				// DBLP titles carry a trailing period that its own BibTeX
				// output drops; stripping it here keeps titles comparable
				// against the ones extracted from PDFs.
				rec.Title = strings.TrimRight(rec.Title, ".")
				return rec, rec.Title != "", nil
			}
		}
	}
}

// elementText returns the concatenated character data of an element, including
// text inside nested markup. DBLP wraps parts of titles in <i>, <sub>, <sup>
// and <tt>, and the text inside them is part of the title.
func elementText(d *xml.Decoder, se xml.StartElement) (string, error) {
	var b strings.Builder
	depth := 0
	for {
		tok, err := d.Token()
		if err != nil {
			return "", err
		}
		switch t := tok.(type) {
		case xml.CharData:
			b.Write(t)
		case xml.StartElement:
			depth++
		case xml.EndElement:
			if depth == 0 {
				return strings.Join(strings.Fields(b.String()), " "), nil
			}
			depth--
		}
	}
}

// resolveLinks picks the DOI and the canonical URL out of a record's <ee>
// links. DBLP's own BibTeX prefers the DOI resolver as the url when there is a
// DOI, and the first electronic edition otherwise.
func resolveLinks(ees []string) (doi, link string) {
	for _, ee := range ees {
		if rest, ok := strings.CutPrefix(ee, doiPrefix); ok && rest != "" {
			return rest, ee
		}
	}
	if len(ees) > 0 {
		return "", ees[0]
	}
	return "", ""
}
