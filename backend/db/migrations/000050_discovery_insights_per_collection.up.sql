-- Discovery is per-collection now: a collection is a thematic segment of the
-- library, and a ranking produced for one says nothing about another. The
-- cached ranking therefore has to be keyed by (user, collection) rather than by
-- user alone.
--
-- Existing rows were produced from a library-wide candidate set and cannot be
-- attributed to any one collection, so they are dropped rather than migrated;
-- the next visit regenerates.
DELETE FROM discovery_insights;

ALTER TABLE discovery_insights ADD COLUMN IF NOT EXISTS collection TEXT NOT NULL DEFAULT '';
ALTER TABLE discovery_insights DROP CONSTRAINT IF EXISTS discovery_insights_pkey;
ALTER TABLE discovery_insights ADD PRIMARY KEY (user_id, collection);
