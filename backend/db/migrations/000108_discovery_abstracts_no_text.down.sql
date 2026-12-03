-- The text is gone; restoring the column brings back an empty cache, which
-- the next lookups refill.
ALTER TABLE discovery_abstracts ADD COLUMN IF NOT EXISTS abstract TEXT NOT NULL DEFAULT '';
ALTER TABLE discovery_abstracts DROP COLUMN IF EXISTS has_abstract;
UPDATE discovery_abstracts SET fetched_at = 'epoch';
