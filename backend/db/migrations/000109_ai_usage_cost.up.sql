-- Prompt-cache breakdown and how each row's cost was derived. cached_tokens
-- (cache reads) and cache_write_tokens are subsets of input_tokens, billed at
-- their own meters. cost_basis: 'exact' priced from the provider's breakdown
-- when recorded, 'backfill' priced later without a cache breakdown, 'unpriced'
-- for a model with no known rates, '' not priced yet.
ALTER TABLE ai_usage_events
    ADD COLUMN IF NOT EXISTS cached_tokens      BIGINT NOT NULL DEFAULT 0 CHECK (cached_tokens >= 0),
    ADD COLUMN IF NOT EXISTS cache_write_tokens BIGINT NOT NULL DEFAULT 0 CHECK (cache_write_tokens >= 0),
    ADD COLUMN IF NOT EXISTS cost_currency      TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS cost_basis         TEXT NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS idx_ai_usage_events_unpriced
    ON ai_usage_events (id) WHERE cost_basis IN ('', 'unpriced');
