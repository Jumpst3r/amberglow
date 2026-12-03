package db

import (
	"fmt"
	"strings"
	"time"
)

// The console's chunk and storage diagnostics: how big documents are once
// chunked, how close they come to the per-document embedding limit, and which
// are stored without being embedded.
//
// Metadata only, by construction. Every figure here is read from counters on
// the documents row (chunk_count, page_count, file_size_bytes, the
// embedding_skipped and import_state markers, timestamps) and the owner's
// account id, which the console already lists. No query touches a title, a
// file name, an abstract, a chunk, a note or anything else the user wrote or
// uploaded; a document is identified by its opaque id alone.

// ChunkStatsSummary is the library-wide tally.
type ChunkStatsSummary struct {
	Documents    int `json:"documents"`
	WithPDF      int `json:"with_pdf"`
	Embedded     int `json:"embedded"`
	TooLarge     int `json:"too_large"`
	SkippedOther int `json:"skipped_other"`
	// A stored PDF with no chunks and no recorded reason: the ingest ended
	// without indexing it, which the pipeline is not supposed to do.
	Unexplained int   `json:"unexplained"`
	Importing   int   `json:"importing"`
	NoPDF       int   `json:"no_pdf"`
	NearLimit   int   `json:"near_limit"`
	TotalChunks int64 `json:"total_chunks"`
	TotalBytes  int64 `json:"total_bytes"`
	TotalPages  int64 `json:"total_pages"`
	Users       int   `json:"users"`
}

// Distribution is a column's spread over the documents it applies to.
type Distribution struct {
	Count int     `json:"count"`
	Mean  float64 `json:"mean"`
	P50   float64 `json:"p50"`
	P90   float64 `json:"p90"`
	P99   float64 `json:"p99"`
	Max   int64   `json:"max"`
}

// Bucket is one bar of a histogram: documents with a value in [Min, Max]
// (Max -1 for no upper bound).
type Bucket struct {
	Label string `json:"label"`
	Min   int64  `json:"min"`
	Max   int64  `json:"max"`
	Count int    `json:"count"`
}

// ChunkUserRow is one account's documents, in numbers.
type ChunkUserRow struct {
	UserID      string  `json:"user_id"`
	Documents   int     `json:"documents"`
	WithPDF     int     `json:"with_pdf"`
	Chunks      int64   `json:"chunks"`
	MeanChunks  float64 `json:"mean_chunks"`
	MaxChunks   int     `json:"max_chunks"`
	NotEmbedded int     `json:"not_embedded"`
	TooLarge    int     `json:"too_large"`
	Bytes       int64   `json:"bytes"`
	Pages       int64   `json:"pages"`
}

// ChunkDocRow is one document, by id and counters only.
type ChunkDocRow struct {
	ID               string    `json:"id"`
	UserID           string    `json:"user_id"`
	Chunks           int       `json:"chunks"`
	Pages            int       `json:"pages"`
	Bytes            int64     `json:"bytes"`
	EmbeddingSkipped string    `json:"embedding_skipped"`
	ImportState      string    `json:"import_state"`
	HasPDF           bool      `json:"has_pdf"`
	CreatedAt        time.Time `json:"created_at"`
}

// ChunkStats is the console's chunks page.
type ChunkStats struct {
	Threshold   int               `json:"threshold"`
	NearLimitAt int               `json:"near_limit_at"`
	Summary     ChunkStatsSummary `json:"summary"`
	Chunks      Distribution      `json:"chunks"`
	FileBytes   Distribution      `json:"file_bytes"`
	Pages       Distribution      `json:"pages"`
	ChunkHist   []Bucket          `json:"chunk_histogram"`
	SizeHist    []Bucket          `json:"size_histogram"`
	TopUsers    []ChunkUserRow    `json:"top_users"`
	LargestDocs []ChunkDocRow     `json:"largest_documents"`
	NotEmbedded []ChunkDocRow     `json:"not_embedded"`
}

// liveDocs is every document still in a library, with its stored-PDF flag
// computed once. It exposes counters and markers only (see the file comment).
const liveDocs = `(
	SELECT id, COALESCE(user_id, '') AS user_id, COALESCE(chunk_count, 0) AS chunk_count,
	       COALESCE(page_count, 0) AS page_count, COALESCE(file_size_bytes, 0) AS file_size_bytes, embedding_skipped,
	       import_state, created_at, (COALESCE(pdf_blob_name, '') <> '') AS has_pdf
	FROM documents WHERE deleted_at IS NULL AND import_state <> '` + ImportStateWriting + `'
) d`

// notEmbeddedCond is a document with a stored PDF and nothing in the index:
// skipped on purpose, or for no recorded reason. Rows still importing are
// left out; they are on their way.
const notEmbeddedCond = `d.has_pdf AND d.chunk_count = 0 AND d.import_state = ''`

// GetChunkStats computes the chunks page. threshold is the per-document chunk
// limit ingestion embeds up to; topUsers and docLimit cap the two lists.
func GetChunkStats(threshold, topUsers, docLimit int) (*ChunkStats, error) {
	if threshold <= 0 {
		threshold = 1
	}
	near := threshold * 8 / 10
	s := &ChunkStats{
		Threshold: threshold, NearLimitAt: near,
		TopUsers: []ChunkUserRow{}, LargestDocs: []ChunkDocRow{}, NotEmbedded: []ChunkDocRow{},
	}

	sm := &s.Summary
	if err := DB.QueryRow(`
		SELECT COUNT(*),
		       COUNT(*) FILTER (WHERE d.has_pdf),
		       COUNT(*) FILTER (WHERE d.chunk_count > 0),
		       COUNT(*) FILTER (WHERE d.embedding_skipped = $1),
		       COUNT(*) FILTER (WHERE d.embedding_skipped NOT IN ('', $1)),
		       COUNT(*) FILTER (WHERE `+notEmbeddedCond+` AND d.embedding_skipped = ''),
		       COUNT(*) FILTER (WHERE d.import_state <> ''),
		       COUNT(*) FILTER (WHERE NOT d.has_pdf AND d.import_state = ''),
		       COUNT(*) FILTER (WHERE d.chunk_count >= $2),
		       COALESCE(SUM(d.chunk_count), 0), COALESCE(SUM(d.file_size_bytes), 0), COALESCE(SUM(d.page_count), 0),
		       COUNT(DISTINCT d.user_id)
		FROM `+liveDocs, EmbeddingSkippedTooLarge, near).Scan(
		&sm.Documents, &sm.WithPDF, &sm.Embedded, &sm.TooLarge, &sm.SkippedOther, &sm.Unexplained,
		&sm.Importing, &sm.NoPDF, &sm.NearLimit, &sm.TotalChunks, &sm.TotalBytes, &sm.TotalPages, &sm.Users); err != nil {
		return nil, fmt.Errorf("chunk summary: %w", err)
	}

	var err error
	if s.Chunks, err = docDistribution("d.chunk_count", "d.chunk_count > 0"); err != nil {
		return nil, err
	}
	if s.FileBytes, err = docDistribution("d.file_size_bytes", "d.has_pdf AND d.file_size_bytes > 0"); err != nil {
		return nil, err
	}
	if s.Pages, err = docDistribution("d.page_count", "d.has_pdf AND d.page_count > 0"); err != nil {
		return nil, err
	}

	// Chunk buckets close on the limit, so the last bar is the documents
	// about to tip over it; those past it hold no chunks and are counted in
	// the summary as too large.
	chunkEdges := []int64{50, 100, 250, 500, 1000}
	if t := int64(threshold); t > 1000 {
		if t > 1500 {
			chunkEdges = append(chunkEdges, 1500)
		}
		chunkEdges = append(chunkEdges, t)
	}
	if s.ChunkHist, err = docHistogram("d.chunk_count", "d.chunk_count > 0", 1, chunkEdges, plainLabel); err != nil {
		return nil, err
	}
	const mb = 1 << 20
	if s.SizeHist, err = docHistogram("d.file_size_bytes", "d.has_pdf AND d.file_size_bytes > 0", 1,
		[]int64{1 * mb, 5 * mb, 10 * mb, 25 * mb, 50 * mb}, mbLabel); err != nil {
		return nil, err
	}

	rows, err := DB.Query(`
		SELECT d.user_id, COUNT(*), COUNT(*) FILTER (WHERE d.has_pdf),
		       COALESCE(SUM(d.chunk_count), 0),
		       COALESCE(AVG(d.chunk_count) FILTER (WHERE d.chunk_count > 0), 0),
		       COALESCE(MAX(d.chunk_count), 0),
		       COUNT(*) FILTER (WHERE `+notEmbeddedCond+`),
		       COUNT(*) FILTER (WHERE d.embedding_skipped = $1),
		       COALESCE(SUM(d.file_size_bytes), 0), COALESCE(SUM(d.page_count), 0)
		FROM `+liveDocs+`
		GROUP BY d.user_id
		ORDER BY 4 DESC, 2 DESC, 1
		LIMIT $2`, EmbeddingSkippedTooLarge, topUsers)
	if err != nil {
		return nil, fmt.Errorf("chunk users: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var u ChunkUserRow
		if err := rows.Scan(&u.UserID, &u.Documents, &u.WithPDF, &u.Chunks, &u.MeanChunks, &u.MaxChunks,
			&u.NotEmbedded, &u.TooLarge, &u.Bytes, &u.Pages); err != nil {
			return nil, err
		}
		s.TopUsers = append(s.TopUsers, u)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	if s.LargestDocs, err = docRows(`d.chunk_count > 0`, `d.chunk_count DESC, d.created_at DESC`, docLimit); err != nil {
		return nil, err
	}
	if s.NotEmbedded, err = docRows(notEmbeddedCond, `d.created_at DESC`, docLimit); err != nil {
		return nil, err
	}
	return s, nil
}

func docDistribution(col, where string) (Distribution, error) {
	var d Distribution
	err := DB.QueryRow(`
		SELECT COUNT(*), COALESCE(AVG(`+col+`), 0),
		       COALESCE(percentile_cont(0.5) WITHIN GROUP (ORDER BY `+col+`), 0),
		       COALESCE(percentile_cont(0.9) WITHIN GROUP (ORDER BY `+col+`), 0),
		       COALESCE(percentile_cont(0.99) WITHIN GROUP (ORDER BY `+col+`), 0),
		       COALESCE(MAX(`+col+`), 0)
		FROM `+liveDocs+` WHERE `+where).Scan(&d.Count, &d.Mean, &d.P50, &d.P90, &d.P99, &d.Max)
	if err != nil {
		return d, fmt.Errorf("distribution of %s: %w", col, err)
	}
	return d, nil
}

// docHistogram counts documents into buckets [lo, e0], (e0, e1], …, (eN, ∞).
// Every bucket is returned, empty ones included, so the bars keep their
// places from one load to the next.
func docHistogram(col, where string, lo int64, edges []int64, label func(lo, hi int64) string) ([]Bucket, error) {
	buckets := make([]Bucket, 0, len(edges)+1)
	var cases strings.Builder
	cases.WriteString("CASE")
	prev := lo
	for i, e := range edges {
		fmt.Fprintf(&cases, " WHEN %s <= %d THEN %d", col, e, i)
		buckets = append(buckets, Bucket{Label: label(prev, e), Min: prev, Max: e})
		prev = e + 1
	}
	fmt.Fprintf(&cases, " ELSE %d END", len(edges))
	buckets = append(buckets, Bucket{Label: label(prev, -1), Min: prev, Max: -1})

	rows, err := DB.Query(`SELECT ` + cases.String() + ` AS b, COUNT(*) FROM ` + liveDocs + ` WHERE ` + where + ` GROUP BY 1`)
	if err != nil {
		return nil, fmt.Errorf("histogram of %s: %w", col, err)
	}
	defer rows.Close()
	for rows.Next() {
		var b, n int
		if err := rows.Scan(&b, &n); err != nil {
			return nil, err
		}
		if b >= 0 && b < len(buckets) {
			buckets[b].Count = n
		}
	}
	return buckets, rows.Err()
}

func plainLabel(lo, hi int64) string {
	if hi < 0 {
		return fmt.Sprintf("over %d", lo-1)
	}
	return fmt.Sprintf("%d–%d", lo, hi)
}

func mbLabel(lo, hi int64) string {
	const mb = 1 << 20
	if hi < 0 {
		return fmt.Sprintf("over %d MB", (lo-1)/mb)
	}
	if lo <= 1 {
		return fmt.Sprintf("under %d MB", hi/mb)
	}
	return fmt.Sprintf("%d–%d MB", (lo-1)/mb, hi/mb)
}

func docRows(where, order string, limit int) ([]ChunkDocRow, error) {
	rows, err := DB.Query(`
		SELECT d.id::text, d.user_id, d.chunk_count, d.page_count, d.file_size_bytes,
		       d.embedding_skipped, d.import_state, d.has_pdf, d.created_at
		FROM `+liveDocs+` WHERE `+where+` ORDER BY `+order+` LIMIT $1`, limit)
	if err != nil {
		return nil, fmt.Errorf("chunk documents: %w", err)
	}
	defer rows.Close()
	out := []ChunkDocRow{}
	for rows.Next() {
		var r ChunkDocRow
		if err := rows.Scan(&r.ID, &r.UserID, &r.Chunks, &r.Pages, &r.Bytes, &r.EmbeddingSkipped,
			&r.ImportState, &r.HasPDF, &r.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
