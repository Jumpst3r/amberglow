-- What came of reading a document's leading pages for its kind of work and
-- its facts (type, issuer, number, date): 'ok' (typed), 'unknown' (read, but
-- the pages did not say), 'failed' (the model could not be asked), 'no_text'
-- (an image-only PDF), or '' (never tried: rows from before this column, and
-- ones typed by their source). A failed read is retried by the metadata
-- backfill instead of leaving the row untyped for good.
ALTER TABLE documents ADD COLUMN IF NOT EXISTS work_inference TEXT NOT NULL DEFAULT '';
ALTER TABLE documents ADD COLUMN IF NOT EXISTS work_inferred_at TIMESTAMPTZ;
CREATE INDEX IF NOT EXISTS documents_work_inference_failed_idx
    ON documents (id) WHERE work_inference = 'failed' AND deleted_at IS NULL;
