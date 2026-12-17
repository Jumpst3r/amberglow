-- Storage set aside for work in flight, so a burst of imports cannot each pass
-- the storage check before any of them is recorded: an extension or URL
-- import between its check and its document row, an ingestion job until its
-- row carries the PDF's size, an open chunked Zotero upload. A reservation
-- counts against its owner's storage limit (size_bytes) and document limit
-- (documents) until it is released, it expires, or, when it belongs to a job
-- (job_id), the job is no longer queued, running or paused.
CREATE TABLE IF NOT EXISTS storage_reservations (
    key        TEXT PRIMARY KEY,
    user_id    TEXT NOT NULL,
    size_bytes BIGINT NOT NULL DEFAULT 0,
    documents  INTEGER NOT NULL DEFAULT 0,
    job_id     UUID REFERENCES jobs(id) ON DELETE CASCADE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    expires_at TIMESTAMPTZ NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_storage_reservations_user ON storage_reservations (user_id, expires_at);
CREATE INDEX IF NOT EXISTS idx_storage_reservations_expiry ON storage_reservations (expires_at);
CREATE INDEX IF NOT EXISTS idx_storage_reservations_job ON storage_reservations (job_id) WHERE job_id IS NOT NULL;
