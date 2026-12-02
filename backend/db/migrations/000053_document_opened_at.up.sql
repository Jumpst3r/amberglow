-- When the owner first opened a paper, so the library can mark the ones they
-- have never looked at.
--
-- A paper arrives from an upload, a URL import, Zotero, the extension or an
-- agent, and until now nothing recorded whether it had ever been read. The
-- library therefore looked the same the moment a batch import finished as it
-- did a month later, and the papers that had just landed were the hardest
-- thing on the shelf to find.
--
-- NULL means "never opened", which is what the "New" marker keys off. Existing
-- rows are backfilled rather than left NULL: every paper already in a library
-- has had its chance to be seen, and marking a settled shelf entirely new
-- would make the indicator noise on the very first load after deploying it.
-- reading_progress_updated_at is preferred where it exists because it is the
-- one timestamp that records an actual read.
ALTER TABLE documents ADD COLUMN IF NOT EXISTS opened_at TIMESTAMPTZ;

UPDATE documents
SET opened_at = COALESCE(reading_progress_updated_at, updated_at, created_at)
WHERE opened_at IS NULL;
