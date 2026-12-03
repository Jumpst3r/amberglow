-- When the owner first opened a paper, so the library can mark the ones they
-- have never looked at.
--
-- NULL means "never opened", which is what the "New" marker keys off. Existing
-- rows are backfilled rather than left NULL: every paper already in a library
-- has had its chance to be seen, and marking a settled shelf entirely new
-- would make the indicator noise on the very first load after upgrading.
-- reading_progress_updated_at is preferred where it exists because it is the
-- one timestamp that records an actual read.
ALTER TABLE documents ADD COLUMN IF NOT EXISTS opened_at TIMESTAMPTZ;

UPDATE documents
SET opened_at = COALESCE(reading_progress_updated_at, updated_at, created_at)
WHERE opened_at IS NULL;
