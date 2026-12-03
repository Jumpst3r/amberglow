-- Per-query RAG telemetry: one row per pipeline run. Used by the admin
-- "RAG metrics" tab to baseline score distributions before tuning changes.
CREATE TABLE IF NOT EXISTS rag_query_metrics (
    id                              BIGSERIAL PRIMARY KEY,
    created_at                      TIMESTAMPTZ NOT NULL DEFAULT now(),
    user_id                         TEXT,
    conversation_id                 TEXT,
    query_type                      TEXT,
    pipeline                        TEXT NOT NULL DEFAULT 'multi_doc',
    num_candidates                  INTEGER NOT NULL DEFAULT 0,
    rerank_input_count              INTEGER NOT NULL DEFAULT 0,
    rerank_output_count             INTEGER NOT NULL DEFAULT 0,
    rerank_top1_eq_rrf_top1         BOOLEAN,
    dropped_below_threshold_count   INTEGER NOT NULL DEFAULT 0,
    -- Top-10-after-RRF per-signal score samples (length up to 10 each).
    text_dense_scores               DOUBLE PRECISION[] NOT NULL DEFAULT '{}',
    heading_dense_scores            DOUBLE PRECISION[] NOT NULL DEFAULT '{}',
    text_sparse_scores              DOUBLE PRECISION[] NOT NULL DEFAULT '{}',
    heading_sparse_scores           DOUBLE PRECISION[] NOT NULL DEFAULT '{}',
    cross_query_rrf_scores          DOUBLE PRECISION[] NOT NULL DEFAULT '{}',
    -- Rerank relevance scores for every reranked source.
    rerank_scores                   DOUBLE PRECISION[] NOT NULL DEFAULT '{}'
);

CREATE INDEX IF NOT EXISTS idx_rag_query_metrics_created_at ON rag_query_metrics (created_at DESC);
CREATE INDEX IF NOT EXISTS idx_rag_query_metrics_user_id ON rag_query_metrics (user_id);

-- Pre-aggregated daily roll-ups so the admin UI renders fast over long horizons.
CREATE TABLE IF NOT EXISTS rag_query_metrics_daily (
    day                             DATE PRIMARY KEY,
    query_count                     INTEGER NOT NULL,
    median_rerank_top1              DOUBLE PRECISION,
    avg_rerank_input                DOUBLE PRECISION,
    avg_rerank_output               DOUBLE PRECISION,
    threshold_drop_fraction         DOUBLE PRECISION,
    -- Histogram buckets for quick rendering. JSON: {"bucket_edges":[...],"counts":[...]}
    rerank_score_hist               JSONB,
    cross_query_rrf_hist            JSONB,
    text_dense_hist                 JSONB,
    heading_dense_hist              JSONB,
    text_sparse_hist                JSONB,
    heading_sparse_hist             JSONB,
    updated_at                      TIMESTAMPTZ NOT NULL DEFAULT now()
);
