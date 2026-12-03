-- Where an imported paper is in its import. '' is a settled row.
--   'writing'      the importer is still filling the row in (fields,
--                  collections, tags, creators); the library list leaves it
--                  out until it is whole, so no half-written row is shown.
--   'pdf_pending'  the row is whole and its PDF is queued for ingestion; the
--                  library shows the PDF as on its way, not missing.
-- Cleared by the attach, by a failed ingest, and by a maintenance sweep for
-- anything an importer or worker left behind.
ALTER TABLE documents ADD COLUMN IF NOT EXISTS import_state TEXT NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS documents_import_state_idx ON documents (import_state) WHERE import_state <> '';
