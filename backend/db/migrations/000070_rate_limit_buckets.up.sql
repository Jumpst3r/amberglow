-- Shared token buckets for request rate limiting.
--
-- The limiter used to keep its buckets in a process-local map, which meant the
-- published limits were only ever the per-replica limits: the API runs several
-- replicas behind one address, so a stated "1 request per minute" was in
-- practice one per minute per replica, and every restart handed the caller a
-- full burst again. Keeping the buckets here makes a limit a property of the
-- account rather than of whichever replica answered.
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
