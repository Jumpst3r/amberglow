-- Durable PDF processing queue. Replaces the in-process Go channel so multiple
-- backend replicas can pull work without double-processing (SKIP LOCKED).
-- blob_name is empty when blob storage is not configured and file_path is used.
-- claimed_by holds a per-replica identifier (hostname) for observability.
CREATE TABLE IF NOT EXISTS pdf_work_queue (
    job_id      UUID PRIMARY KEY REFERENCES jobs(id) ON DELETE CASCADE,
    blob_name   TEXT NOT NULL DEFAULT '',
    file_path   TEXT NOT NULL DEFAULT '',
    claimed_at  TIMESTAMPTZ,
    claimed_by  TEXT NOT NULL DEFAULT ''
);
