DROP INDEX IF EXISTS idx_ai_usage_events_unpriced;
ALTER TABLE ai_usage_events
    DROP COLUMN IF EXISTS cached_tokens,
    DROP COLUMN IF EXISTS cache_write_tokens,
    DROP COLUMN IF EXISTS cost_currency,
    DROP COLUMN IF EXISTS cost_basis;
