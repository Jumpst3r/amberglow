-- Finer per-phase ingestion timings. queue_duration_ms used to run from job
-- submission to the start of extraction, so it also held the PDF download,
-- the page count and any wait for a parser slot; it now stops at the claim.
-- The post-extraction remainder (processing - queue - extraction) is split
-- into metadata inference, embedding and index & save.
ALTER TABLE documents ADD COLUMN IF NOT EXISTS fetch_duration_ms INTEGER DEFAULT 0;
ALTER TABLE documents ADD COLUMN IF NOT EXISTS parser_wait_ms INTEGER DEFAULT 0;
ALTER TABLE documents ADD COLUMN IF NOT EXISTS metadata_duration_ms INTEGER DEFAULT 0;
ALTER TABLE documents ADD COLUMN IF NOT EXISTS embedding_duration_ms INTEGER DEFAULT 0;
ALTER TABLE documents ADD COLUMN IF NOT EXISTS indexing_duration_ms INTEGER DEFAULT 0;
