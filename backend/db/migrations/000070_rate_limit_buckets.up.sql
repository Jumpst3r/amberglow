-- Shared token buckets for request rate limiting.
--
-- Buckets live here rather than in process memory so a limit holds across
-- every API replica behind one address and survives restarts: it is a
-- property of the account, not of whichever replica answered.
--
-- One row per (limiter name, caller) pair. tokens is a fractional token count
-- refilled lazily from updated_at on each check, so nothing has to run on a
-- timer to keep a bucket current.
CREATE TABLE IF NOT EXISTS rate_limit_buckets (
    bucket_key TEXT PRIMARY KEY,
    tokens     DOUBLE PRECISION NOT NULL,
    updated_at TIMESTAMPTZ      NOT NULL DEFAULT now()
);

-- Supports the sweep that drops buckets which have had time to refill fully
-- and therefore no longer say anything.
CREATE INDEX IF NOT EXISTS idx_rate_limit_buckets_updated_at
    ON rate_limit_buckets (updated_at);
