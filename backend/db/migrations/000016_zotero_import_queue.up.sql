-- Durable queue for Zotero RDF import jobs. Mirrors pdf_work_queue: the API
-- tier stages the uploaded archive (blob_name when blob storage is enabled,
-- otherwise file_path on shared local disk) and inserts one row here. The
-- ingestion-worker claims rows with SKIP LOCKED, runs the heavy unzip+parse+
-- per-PDF dispatch off the API tier, and deletes the row when done.
CREATE TABLE IF NOT EXISTS zotero_import_queue (
    job_id      UUID PRIMARY KEY REFERENCES jobs(id) ON DELETE CASCADE,
    blob_name   TEXT NOT NULL DEFAULT '',
    file_path   TEXT NOT NULL DEFAULT '',
    claimed_at  TIMESTAMPTZ,
    claimed_by  TEXT NOT NULL DEFAULT ''
);
