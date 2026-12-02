package db

import (
	"time"

	"github.com/lib/pq"
)

// TakeSystemSnapshot records today's figures once. With several replicas the
// first one to run wins and the rest are no-ops.
func TakeSystemSnapshot() error {
	_, err := DB.Exec(`
		INSERT INTO system_snapshots (day, db_bytes, stored_pdf_bytes, chunk_count, document_count, user_count)
		SELECT CURRENT_DATE,
			pg_database_size(current_database()),
			COALESCE((SELECT SUM(file_size_bytes) FROM documents), 0),
			COALESCE((SELECT SUM(chunk_count) FROM documents WHERE deleted_at IS NULL), 0),
			(SELECT COUNT(*) FROM documents WHERE deleted_at IS NULL),
			(SELECT COUNT(*) FROM users)
		ON CONFLICT (day) DO NOTHING
	`)
	return err
}

// RouteMetricsRow is one flush of one replica's tallies for one route.
type RouteMetricsRow struct {
	Bucket      time.Time
	Route       string
	Method      string
	Requests    int
	Errors4xx   int
	Errors5xx   int
	RateLimited int
	TotalMs     int64
	LatencyHist []int64
}

// InsertRouteMetrics appends flushed tallies.
func InsertRouteMetrics(rows []RouteMetricsRow) error {
	if len(rows) == 0 {
		return nil
	}
	tx, err := DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	stmt, err := tx.Prepare(`
		INSERT INTO api_request_metrics (bucket, route, method, requests, errors_4xx, errors_5xx, rate_limited, total_ms, latency_hist)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
	`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, r := range rows {
		if _, err := stmt.Exec(r.Bucket, r.Route, r.Method, r.Requests, r.Errors4xx, r.Errors5xx, r.RateLimited, r.TotalMs, pq.Array(r.LatencyHist)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// PruneRouteMetrics drops rows older than keep.
func PruneRouteMetrics(keep time.Duration) error {
	_, err := DB.Exec(`DELETE FROM api_request_metrics WHERE bucket < NOW() - make_interval(secs => $1)`, keep.Seconds())
	return err
}

// ListRouteMetrics returns every flushed row since since, for the reader to
// aggregate.
func ListRouteMetrics(since time.Time) ([]RouteMetricsRow, error) {
	rows, err := DB.Query(`
		SELECT bucket, route, method, requests, errors_4xx, errors_5xx, rate_limited, total_ms, latency_hist
		FROM api_request_metrics WHERE bucket >= $1
	`, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RouteMetricsRow{}
	for rows.Next() {
		var r RouteMetricsRow
		var hist pq.Int64Array
		if err := rows.Scan(&r.Bucket, &r.Route, &r.Method, &r.Requests, &r.Errors4xx, &r.Errors5xx, &r.RateLimited, &r.TotalMs, &hist); err != nil {
			return nil, err
		}
		r.LatencyHist = hist
		out = append(out, r)
	}
	return out, rows.Err()
}
