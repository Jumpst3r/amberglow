-- Async cleanup queue for documents the user has just deleted from Postgres.
-- The DELETE handler removes the documents row immediately so the request
-- returns fast; the ingestion worker drains this queue to delete the
-- corresponding Qdrant chunks and PDF blob in the background. Both of those
-- targets can be slow (Qdrant may be cold; a remote blob store is a network hop) and
-- both are idempotent, so deferring them off the request path is safe.
CREATE TABLE IF NOT EXISTS document_cleanup_queue (
    doc_id      TEXT PRIMARY KEY,
    blob_name   TEXT NOT NULL DEFAULT '',
    enqueued_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    claimed_at  TIMESTAMPTZ,
    claimed_by  TEXT NOT NULL DEFAULT ''
);
