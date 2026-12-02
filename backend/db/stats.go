package db

import "time"

type UserCount struct {
	UserID   string `json:"user_id"`
	UserName string `json:"user_name"`
	Count    int    `json:"count"`
}

type DailyCount struct {
	Date  string `json:"date"`
	Count int    `json:"count"`
}

type DurationPoint struct {
	Timestamp  string `json:"timestamp"`
	DurationMs int    `json:"duration_ms"`
}

// IngestPhases is time per ingestion phase (see IngestTimings), averaged or
// for one document depending on where it appears.
type IngestPhases struct {
	QueueMs      int `json:"queue_ms"`
	FetchMs      int `json:"fetch_ms"`
	ParserWaitMs int `json:"parser_wait_ms"`
	ExtractionMs int `json:"extraction_ms"`
	MetadataMs   int `json:"metadata_ms"`
	EmbeddingMs  int `json:"embedding_ms"`
	IndexingMs   int `json:"indexing_ms"`
}

// DailyLatencyBreakdown is one day's average time per phase over the PDFs
// processed that day, outliers left out; Outliers says how many were.
type DailyLatencyBreakdown struct {
	Date string `json:"date"`
	IngestPhases
	Count    int `json:"count"`
	Outliers int `json:"outliers"`
}

// PdfTimingSummary describes PDF processing time over the last 30 days.
// Averages leave out outliers: documents whose total time is past
// OutlierFenceMs (the larger of Q3 + 3×IQR and three times the median), so
// one stuck PDF does not stand in for the rest. Percentiles cover them all.
type PdfTimingSummary struct {
	Count          int          `json:"count"`
	Outliers       int          `json:"outliers"`
	OutlierFenceMs int          `json:"outlier_fence_ms"`
	P50Ms          int          `json:"p50_ms"`
	P95Ms          int          `json:"p95_ms"`
	AvgTotalMs     int          `json:"avg_total_ms"`
	Avg            IngestPhases `json:"avg"`
}

type DashboardStats struct {
	TotalUsers            int                     `json:"total_users"`
	TotalDocuments        int                     `json:"total_documents"`
	TotalConversations    int                     `json:"total_conversations"`
	TotalChunks           int                     `json:"total_chunks"`
	PdfTiming             PdfTimingSummary        `json:"pdf_timing"`
	AvgQueryDurationMs    int                     `json:"avg_query_duration_ms"`
	DocsPerUser           []UserCount             `json:"docs_per_user"`
	ConvsPerUser          []UserCount             `json:"convs_per_user"`
	DailyConversations    []DailyCount            `json:"daily_conversations"`
	DailyUploads          []DailyCount            `json:"daily_uploads"`
	DailyPdfDuration      []DurationPoint         `json:"daily_pdf_duration"`
	DailyQueryDuration    []DurationPoint         `json:"daily_query_duration"`
	DailyLatencyBreakdown []DailyLatencyBreakdown `json:"daily_latency_breakdown"`
	// Counts only. The console used to list every shared collection by name
	// and every paper without a matching record by title, author, file name
	// and owner; what people keep in their libraries is not the operator's to
	// browse, and the counts are what the health view acts on.
	SharedCollectionCount int `json:"shared_collection_count"`
	MissingMetadataCount  int `json:"missing_metadata_count"`
}

func GetDashboardStats() (*DashboardStats, error) {
	stats := &DashboardStats{
		DocsPerUser:           []UserCount{},
		ConvsPerUser:          []UserCount{},
		DailyConversations:    []DailyCount{},
		DailyUploads:          []DailyCount{},
		DailyPdfDuration:      []DurationPoint{},
		DailyQueryDuration:    []DurationPoint{},
		DailyLatencyBreakdown: []DailyLatencyBreakdown{},
	}

	// Total distinct users (union of document uploaders + conversation users)
	if err := DB.QueryRow(`
		SELECT COUNT(*) FROM (
			SELECT user_id AS email FROM documents WHERE user_id != '' AND deleted_at IS NULL
			UNION
			SELECT user_email AS email FROM conversations WHERE user_email != ''
		) u
	`).Scan(&stats.TotalUsers); err != nil {
		return nil, err
	}

	// Simple totals
	if err := DB.QueryRow(`SELECT COUNT(*) FROM documents WHERE deleted_at IS NULL`).Scan(&stats.TotalDocuments); err != nil {
		return nil, err
	}
	if err := DB.QueryRow(`SELECT COUNT(*) FROM conversations`).Scan(&stats.TotalConversations); err != nil {
		return nil, err
	}
	if err := DB.QueryRow(`SELECT COALESCE(SUM(chunk_count), 0) FROM documents WHERE deleted_at IS NULL`).Scan(&stats.TotalChunks); err != nil {
		return nil, err
	}

	DB.QueryRow(`SELECT COALESCE(AVG(duration_ms), 0)::INTEGER FROM conversations WHERE duration_ms > 0`).Scan(&stats.AvgQueryDurationMs)

	// Documents per user
	rows, err := DB.Query(`
		SELECT d.user_id, COALESCE(MAX(d.user_name), d.user_id), COUNT(*) as cnt
		FROM documents d WHERE d.user_id != '' AND d.deleted_at IS NULL
		GROUP BY d.user_id ORDER BY cnt DESC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var uc UserCount
		if err := rows.Scan(&uc.UserID, &uc.UserName, &uc.Count); err != nil {
			return nil, err
		}
		stats.DocsPerUser = append(stats.DocsPerUser, uc)
	}

	// Conversations per user — join with documents to get a display name
	rows2, err := DB.Query(`
		SELECT c.user_email, COALESCE(MAX(d.user_name), c.user_email), COUNT(*) as cnt
		FROM conversations c
		LEFT JOIN documents d ON d.user_id = c.user_email
		WHERE c.user_email != ''
		GROUP BY c.user_email ORDER BY cnt DESC
	`)
	if err != nil {
		return nil, err
	}
	defer rows2.Close()
	for rows2.Next() {
		var uc UserCount
		if err := rows2.Scan(&uc.UserID, &uc.UserName, &uc.Count); err != nil {
			return nil, err
		}
		stats.ConvsPerUser = append(stats.ConvsPerUser, uc)
	}

	// Daily conversations (last 30 days)
	rows3, err := DB.Query(`
		SELECT created_at::date AS day, COUNT(*)
		FROM conversations
		WHERE created_at >= NOW() - INTERVAL '30 days'
		GROUP BY day ORDER BY day
	`)
	if err != nil {
		return nil, err
	}
	defer rows3.Close()
	for rows3.Next() {
		var dc DailyCount
		var t time.Time
		if err := rows3.Scan(&t, &dc.Count); err != nil {
			return nil, err
		}
		dc.Date = t.Format("2006-01-02")
		stats.DailyConversations = append(stats.DailyConversations, dc)
	}

	// Daily uploads (last 30 days)
	rows4, err := DB.Query(`
		SELECT created_at::date AS day, COUNT(*)
		FROM documents
		WHERE deleted_at IS NULL AND created_at >= NOW() - INTERVAL '30 days'
		GROUP BY day ORDER BY day
	`)
	if err != nil {
		return nil, err
	}
	defer rows4.Close()
	for rows4.Next() {
		var dc DailyCount
		var t time.Time
		if err := rows4.Scan(&t, &dc.Count); err != nil {
			return nil, err
		}
		dc.Date = t.Format("2006-01-02")
		stats.DailyUploads = append(stats.DailyUploads, dc)
	}

	// Per-PDF processing duration (last 30 days)
	rows5, err := DB.Query(`
		SELECT updated_at, processing_duration_ms
		FROM documents
		WHERE deleted_at IS NULL AND processing_duration_ms > 0 AND updated_at >= NOW() - INTERVAL '30 days'
		ORDER BY updated_at
	`)
	if err != nil {
		return nil, err
	}
	defer rows5.Close()
	for rows5.Next() {
		var dp DurationPoint
		var t time.Time
		if err := rows5.Scan(&t, &dp.DurationMs); err != nil {
			return nil, err
		}
		dp.Timestamp = t.Format(time.RFC3339)
		stats.DailyPdfDuration = append(stats.DailyPdfDuration, dp)
	}

	// Per-query response duration (last 30 days)
	rows6, err := DB.Query(`
		SELECT created_at, duration_ms
		FROM conversations
		WHERE duration_ms > 0 AND created_at >= NOW() - INTERVAL '30 days'
		ORDER BY created_at
	`)
	if err != nil {
		return nil, err
	}
	defer rows6.Close()
	for rows6.Next() {
		var dp DurationPoint
		var t time.Time
		if err := rows6.Scan(&t, &dp.DurationMs); err != nil {
			return nil, err
		}
		dp.Timestamp = t.Format(time.RFC3339)
		stats.DailyQueryDuration = append(stats.DailyQueryDuration, dp)
	}

	if err := loadPdfTiming(stats); err != nil {
		return nil, err
	}

	// Shared collections — include a collection when it has an active share
	// link or at least one accepted member. A revoked link by itself is not a
	// share, but an already accepted member keeps the collection shared.
	if err := DB.QueryRow(`
		WITH RECURSIVE shared_roots AS (
			SELECT c.id
			FROM collections c
			WHERE EXISTS (
				SELECT 1 FROM collection_members cm
				WHERE cm.collection_id = c.id
			)
			OR EXISTS (
				SELECT 1 FROM collection_share_links sl
				WHERE sl.collection_id = c.id AND sl.revoked = FALSE
			)
		), shared_ids AS (
			SELECT id FROM shared_roots
			UNION
			SELECT child.id
			FROM collections child
			JOIN shared_ids parent ON parent.id = child.parent_id
		)
		SELECT COUNT(*) FROM shared_ids
	`).Scan(&stats.SharedCollectionCount); err != nil {
		return nil, err
	}

	// Papers whose citation has no upstream record behind it (noRecordWhere).
	if err := DB.QueryRow(`SELECT COUNT(*) FROM documents WHERE ` + noRecordWhere).Scan(&stats.MissingMetadataCount); err != nil {
		return nil, err
	}

	return stats, nil
}

// ingestTimingCTE selects the PDFs processed in the last 30 days with their
// per-phase timings and flags the outliers. Rows written before the finer
// phases were recorded have only queue and extraction; their remainder is
// counted as indexing, which is where most of it went.
const ingestTimingCTE = `
WITH ingests AS (
	SELECT id, updated_at,
	       processing_duration_ms AS total_ms,
	       COALESCE(queue_duration_ms, 0) AS queue_ms,
	       COALESCE(fetch_duration_ms, 0) AS fetch_ms,
	       COALESCE(parser_wait_ms, 0) AS parser_wait_ms,
	       extraction_duration_ms AS extraction_ms,
	       COALESCE(metadata_duration_ms, 0) AS metadata_ms,
	       COALESCE(embedding_duration_ms, 0) AS embedding_ms,
	       CASE WHEN COALESCE(embedding_duration_ms, 0) > 0 THEN COALESCE(indexing_duration_ms, 0)
	            ELSE GREATEST(0, processing_duration_ms - COALESCE(queue_duration_ms, 0) - extraction_duration_ms)
	       END AS indexing_ms
	FROM documents
	WHERE deleted_at IS NULL AND processing_duration_ms > 0 AND extraction_duration_ms > 0
	  AND updated_at >= NOW() - INTERVAL '30 days'
), quartiles AS (
	SELECT percentile_cont(0.25) WITHIN GROUP (ORDER BY total_ms) AS q1,
	       percentile_cont(0.5) WITHIN GROUP (ORDER BY total_ms) AS q2,
	       percentile_cont(0.75) WITHIN GROUP (ORDER BY total_ms) AS q3
	FROM ingests
), fence AS (
	SELECT COALESCE(GREATEST(q3 + 3 * (q3 - q1), 3 * q2), 0) AS ms FROM quartiles
), flagged AS (
	SELECT i.*, i.total_ms > f.ms AS outlier FROM ingests i CROSS JOIN fence f
)`

// phaseAvgs averages each phase over the rows that are not outliers.
const phaseAvgs = `
	COALESCE(AVG(queue_ms) FILTER (WHERE NOT outlier), 0)::INTEGER,
	COALESCE(AVG(fetch_ms) FILTER (WHERE NOT outlier), 0)::INTEGER,
	COALESCE(AVG(parser_wait_ms) FILTER (WHERE NOT outlier), 0)::INTEGER,
	COALESCE(AVG(extraction_ms) FILTER (WHERE NOT outlier), 0)::INTEGER,
	COALESCE(AVG(metadata_ms) FILTER (WHERE NOT outlier), 0)::INTEGER,
	COALESCE(AVG(embedding_ms) FILTER (WHERE NOT outlier), 0)::INTEGER,
	COALESCE(AVG(indexing_ms) FILTER (WHERE NOT outlier), 0)::INTEGER`

func (p *IngestPhases) scanDest() []any {
	return []any{&p.QueueMs, &p.FetchMs, &p.ParserWaitMs, &p.ExtractionMs, &p.MetadataMs, &p.EmbeddingMs, &p.IndexingMs}
}

// loadPdfTiming fills the PDF processing-time summary and daily breakdown.
func loadPdfTiming(stats *DashboardStats) error {
	pt := &stats.PdfTiming
	dest := append([]any{&pt.Count, &pt.Outliers, &pt.OutlierFenceMs, &pt.P50Ms, &pt.P95Ms, &pt.AvgTotalMs}, pt.Avg.scanDest()...)
	if err := DB.QueryRow(ingestTimingCTE + `
		SELECT COUNT(*) FILTER (WHERE NOT outlier),
		       COUNT(*) FILTER (WHERE outlier),
		       (SELECT ms FROM fence)::INTEGER,
		       COALESCE(percentile_cont(0.5) WITHIN GROUP (ORDER BY total_ms), 0)::INTEGER,
		       COALESCE(percentile_cont(0.95) WITHIN GROUP (ORDER BY total_ms), 0)::INTEGER,
		       COALESCE(AVG(total_ms) FILTER (WHERE NOT outlier), 0)::INTEGER,` + phaseAvgs + `
		FROM flagged
	`).Scan(dest...); err != nil {
		return err
	}

	rows, err := DB.Query(ingestTimingCTE + `
		SELECT updated_at::date AS day,
		       COUNT(*) FILTER (WHERE NOT outlier),
		       COUNT(*) FILTER (WHERE outlier),` + phaseAvgs + `
		FROM flagged
		GROUP BY day ORDER BY day
	`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var d DailyLatencyBreakdown
		var t time.Time
		if err := rows.Scan(append([]any{&t, &d.Count, &d.Outliers}, d.scanDest()...)...); err != nil {
			return err
		}
		d.Date = t.Format("2006-01-02")
		stats.DailyLatencyBreakdown = append(stats.DailyLatencyBreakdown, d)
	}
	return rows.Err()
}
