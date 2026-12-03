-- Tracks the last time a document's citation metadata (references, cited-by
-- count, citing papers) was refreshed from the upstream APIs. Drives the
-- per-paper 24h refresh throttle. Distinct from citation_count_fetched_at,
-- which only records when the cited-by count was last stored.
ALTER TABLE documents ADD COLUMN IF NOT EXISTS citations_refreshed_at TIMESTAMP DEFAULT NULL;
