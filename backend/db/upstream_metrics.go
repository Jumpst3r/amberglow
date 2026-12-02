package db

import (
	"time"
)

// InsertUpstreamRequest persists one outgoing third-party API round trip. It is
// best-effort: a nil DB (before init / in some tests) is a silent no-op, and any
// error is returned for the caller to ignore. status is the HTTP status code, or
// 0 when the transport failed before a response was received.
func InsertUpstreamRequest(api, host, method string, status, durationMs int) error {
	if DB == nil {
		return nil
	}
	_, err := DB.Exec(`
		INSERT INTO upstream_request_log (api, host, method, status_code, duration_ms)
		VALUES ($1, $2, $3, $4, $5)
	`, api, host, method, status, durationMs)
	return err
}

// ── Dashboard payload ───────────────────────────────────────────────────────

// ── Roll-up & retention ─────────────────────────────────────────────────────

// RollupUpstreamRequestsDaily recomputes the daily roll-up for the trailing
// window from the raw log. Idempotent: each affected (day, api, status) row is
// replaced, so re-running as new requests arrive keeps recent days fresh. The
// trailing window must be shorter than the raw-log retention so every day is
// fully captured before its raw rows are pruned.
func RollupUpstreamRequestsDaily(trailingDays int) error {
	if trailingDays <= 0 {
		trailingDays = 7
	}
	since := time.Now().Add(-time.Duration(trailingDays) * 24 * time.Hour)
	_, err := DB.Exec(`
		INSERT INTO upstream_request_daily (day, api, status_code, request_count, duration_ms_sum, updated_at)
		SELECT (date_trunc('day', created_at AT TIME ZONE 'UTC'))::date AS day,
		       api, status_code, count(*), COALESCE(sum(duration_ms), 0), now()
		FROM upstream_request_log
		WHERE created_at >= $1
		GROUP BY day, api, status_code
		ON CONFLICT (day, api, status_code) DO UPDATE SET
			request_count = EXCLUDED.request_count,
			duration_ms_sum = EXCLUDED.duration_ms_sum,
			updated_at = now()
	`, since)
	return err
}

// PruneUpstreamRequestLog deletes raw request rows older than retainDays. The
// daily roll-up retains the long-horizon view. Returns the number of rows removed.
func PruneUpstreamRequestLog(retainDays int) (int64, error) {
	if retainDays <= 0 {
		retainDays = 14
	}
	cutoff := time.Now().Add(-time.Duration(retainDays) * 24 * time.Hour)
	res, err := DB.Exec(`DELETE FROM upstream_request_log WHERE created_at < $1`, cutoff)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// PruneUpstreamRequestDaily deletes daily roll-up rows older than retainDays.
// Returns the number of rows removed.
func PruneUpstreamRequestDaily(retainDays int) (int64, error) {
	if retainDays <= 0 {
		retainDays = 180
	}
	cutoff := time.Now().UTC().AddDate(0, 0, -retainDays).Format("2006-01-02")
	res, err := DB.Exec(`DELETE FROM upstream_request_daily WHERE day < $1::date`, cutoff)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, nil
}
