-- Immutable, per-model usage ledger. Values come from provider responses, not
-- estimates of prompts, so it is safe to use this table for future quotas.
CREATE TABLE IF NOT EXISTS ai_usage_events (
    id                    BIGSERIAL PRIMARY KEY,
    created_at            TIMESTAMPTZ NOT NULL DEFAULT now(),
    charged_user_id       TEXT NOT NULL DEFAULT '',
    operation             TEXT NOT NULL DEFAULT 'unattributed',
    subject_id            TEXT NOT NULL DEFAULT '',
    provider              TEXT NOT NULL,
    model                 TEXT NOT NULL DEFAULT '',
    input_tokens          BIGINT NOT NULL DEFAULT 0 CHECK (input_tokens >= 0),
    output_tokens         BIGINT NOT NULL DEFAULT 0 CHECK (output_tokens >= 0),
    total_tokens          BIGINT NOT NULL DEFAULT 0 CHECK (total_tokens >= 0),
    billed_units          BIGINT NOT NULL DEFAULT 0 CHECK (billed_units >= 0),
    billing_unit          TEXT NOT NULL DEFAULT '',
    estimated_cost_micros BIGINT NOT NULL DEFAULT 0 CHECK (estimated_cost_micros >= 0)
);

CREATE INDEX IF NOT EXISTS idx_ai_usage_events_user_created
    ON ai_usage_events (charged_user_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_ai_usage_events_created
    ON ai_usage_events (created_at DESC);
