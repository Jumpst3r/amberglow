-- Per-request log of outgoing calls to third-party APIs (Crossref, OpenAlex,
-- OpenCitations, the model and reranker APIs). One row per HTTP round trip,
-- including retries, so the admin "Upstream APIs" tab can chart request volume
-- and status-code outcomes over time.
CREATE TABLE IF NOT EXISTS upstream_request_log (
    id          BIGSERIAL PRIMARY KEY,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    api         TEXT NOT NULL,                 -- logical API name, e.g. "openalex"
    host        TEXT NOT NULL DEFAULT '',      -- request host, e.g. "api.openalex.org"
    method      TEXT NOT NULL DEFAULT 'GET',
    status_code INTEGER NOT NULL DEFAULT 0,    -- 0 = transport error (no response)
    duration_ms INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX IF NOT EXISTS idx_upstream_request_log_created_at ON upstream_request_log (created_at DESC);
CREATE INDEX IF NOT EXISTS idx_upstream_request_log_api ON upstream_request_log (api);
