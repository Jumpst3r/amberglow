-- A document stored without embedding because its owner's AI credits could
-- not cover it (embedding_skipped = 'ai_credits') is indexed again once they
-- can. reindex_requested_at is when a sweep last queued that, so API
-- replicas sweeping at once queue each document once and a failed attempt
-- waits before the next; reindex_attempts stops a document that keeps
-- failing for another reason from being retried for ever.
ALTER TABLE documents ADD COLUMN IF NOT EXISTS reindex_requested_at TIMESTAMPTZ;
ALTER TABLE documents ADD COLUMN IF NOT EXISTS reindex_attempts INT NOT NULL DEFAULT 0;
CREATE INDEX IF NOT EXISTS idx_documents_embedding_skipped_credits
    ON documents (user_id) WHERE embedding_skipped = 'ai_credits' AND deleted_at IS NULL;
