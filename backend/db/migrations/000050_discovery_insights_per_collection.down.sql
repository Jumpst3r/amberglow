-- Collapsing back to one row per user cannot keep several collections' rows, so
-- the cache is emptied on the way down too.
DELETE FROM discovery_insights;

ALTER TABLE discovery_insights DROP CONSTRAINT IF EXISTS discovery_insights_pkey;
ALTER TABLE discovery_insights DROP COLUMN IF EXISTS collection;
ALTER TABLE discovery_insights ADD PRIMARY KEY (user_id);
