-- Pre-aggregated daily roll-up of the upstream request log, keyed by
-- (day, api, status_code) so every dashboard aggregate — per-API volume,
-- status-class series, exact status breakdown, average latency — can be rebuilt
-- from it. Raw rows in upstream_request_log are pruned after a short retention
-- window; these daily rows are kept far longer so the "requests over time" and
-- status-code graphs still render over long horizons.
CREATE TABLE IF NOT EXISTS upstream_request_daily (
    day             DATE NOT NULL,           -- UTC calendar day
    api             TEXT NOT NULL,
    status_code     INTEGER NOT NULL,        -- 0 = transport error
    request_count   INTEGER NOT NULL,
    duration_ms_sum BIGINT NOT NULL,
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (day, api, status_code)
);

CREATE INDEX IF NOT EXISTS idx_upstream_request_daily_day ON upstream_request_daily (day DESC);
