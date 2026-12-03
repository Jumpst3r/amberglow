ALTER TABLE documents DROP COLUMN IF EXISTS fetch_duration_ms;
ALTER TABLE documents DROP COLUMN IF EXISTS parser_wait_ms;
ALTER TABLE documents DROP COLUMN IF EXISTS metadata_duration_ms;
ALTER TABLE documents DROP COLUMN IF EXISTS embedding_duration_ms;
ALTER TABLE documents DROP COLUMN IF EXISTS indexing_duration_ms;
