DROP INDEX IF EXISTS idx_documents_embedding_skipped_credits;
ALTER TABLE documents DROP COLUMN IF EXISTS reindex_attempts;
ALTER TABLE documents DROP COLUMN IF EXISTS reindex_requested_at;
