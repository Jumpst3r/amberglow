-- Async payload-sync queue for Qdrant point payload updates.
-- Moving a paper to another collection or editing its metadata updates the
-- Postgres row immediately (so the request returns fast) and enqueues the
-- corresponding Qdrant payload change here. The ingestion worker drains this
-- queue in the background, keeping Qdrant cold-starts off the request path —
-- mirroring document_cleanup_queue for deletes.
--
-- Keyed by (doc_id, field) so repeated edits to the same field coalesce to a
-- single last-write-wins row, and re-enqueuing resets the claim so a stuck
-- update can be retried.
CREATE TABLE IF NOT EXISTS document_payload_queue (
    doc_id      TEXT NOT NULL,
    field       TEXT NOT NULL,
    value       TEXT NOT NULL DEFAULT '',
    enqueued_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    claimed_at  TIMESTAMPTZ,
    claimed_by  TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (doc_id, field)
);
