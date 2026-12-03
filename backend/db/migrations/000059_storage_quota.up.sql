-- Per-user storage accounting, so a library can be given a size limit.
--
-- file_size_bytes is what a document actually costs: the size of the PDF as it
-- was ingested. It is written by the ingestion worker, which already has the
-- file on local disk, so no extra round trip to blob storage is needed to know
-- it. Rows that predate this column read 0 until the worker's backfill sweep
-- fills them in from blob storage.
ALTER TABLE documents
    ADD COLUMN IF NOT EXISTS file_size_bytes BIGINT NOT NULL DEFAULT 0;

-- A staged upload costs bytes from the moment it lands: between
-- extract-metadata and confirm-upload the PDF is already in blob storage, and
-- dropping forty files on the library stages them all before the first one is
-- confirmed. Counting them keeps that burst inside the limit.
ALTER TABLE pending_uploads
    ADD COLUMN IF NOT EXISTS size_bytes BIGINT NOT NULL DEFAULT 0;

-- Usage is summed per user over the whole of their documents — trashed ones
-- included, because a paper on the trash shelf still occupies its bytes until
-- the reaper purges it. The included column lets that sum come off the index.
CREATE INDEX IF NOT EXISTS idx_documents_user_size
    ON documents (user_id) INCLUDE (file_size_bytes);
