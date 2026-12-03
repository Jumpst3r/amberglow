-- Reference-file import (BibTeX / RIS).
--
-- Two tables, mirroring the Zotero import pattern:
--   * refimport_queue holds the staged upload pointer the worker claims with
--     SKIP LOCKED.
--   * refimport_entries is the per-entry working set: one row per parsed
--     bibliographic record, carrying its parsed payload, any duplicate
--     matches the worker found, and the user's resolution choice. The worker
--     waits in the "awaiting_review" stage until every entry has a non-null
--     resolution, then walks the table again to actually create documents.

CREATE TABLE IF NOT EXISTS refimport_queue (
    job_id      UUID PRIMARY KEY REFERENCES jobs(id) ON DELETE CASCADE,
    blob_name   TEXT NOT NULL DEFAULT '',
    file_path   TEXT NOT NULL DEFAULT '',
    pdfs_blob   TEXT NOT NULL DEFAULT '',
    pdfs_path   TEXT NOT NULL DEFAULT '',
    claimed_at  TIMESTAMPTZ,
    claimed_by  TEXT NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS refimport_entries (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    job_id          UUID NOT NULL REFERENCES jobs(id) ON DELETE CASCADE,
    entry_index     INT NOT NULL,
    parsed          JSONB NOT NULL,
    matches         JSONB,
    resolution      TEXT,           -- null | skip | replace | merge | keep_both
    resolved_fields JSONB,
    document_id     UUID,
    status          TEXT NOT NULL DEFAULT 'pending', -- pending | imported | skipped | failed
    error_message   TEXT NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_refimport_entries_job ON refimport_entries(job_id);
