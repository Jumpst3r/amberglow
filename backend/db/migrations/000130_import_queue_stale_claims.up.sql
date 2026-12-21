-- How many times an import's claim went stale: the worker that held it died
-- or hung mid-import. An import that keeps taking its worker down is failed
-- after a few, rather than handed to the next worker for ever.
ALTER TABLE zotero_import_queue ADD COLUMN IF NOT EXISTS stale_claims INT NOT NULL DEFAULT 0;
ALTER TABLE refimport_queue ADD COLUMN IF NOT EXISTS stale_claims INT NOT NULL DEFAULT 0;
