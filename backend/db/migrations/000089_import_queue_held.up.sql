-- A batch import waiting on its owner (the Zotero preview, a .bib/.ris review
-- of duplicates) stays in its queue, but must not be claimed until the owner
-- answers. Before this, such a job was claimed and released every poll, and
-- because claims take the lowest job id first it could starve every import
-- queued after it.
ALTER TABLE zotero_import_queue ADD COLUMN IF NOT EXISTS held BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE refimport_queue ADD COLUMN IF NOT EXISTS held BOOLEAN NOT NULL DEFAULT FALSE;
