-- Going back needs a fingerprint for every row, and the hash cannot be
-- recomputed here, so the cache is emptied and refilled by the next visit.
DELETE FROM discovery_insights;

ALTER TABLE discovery_insights ADD COLUMN IF NOT EXISTS fingerprint TEXT NOT NULL DEFAULT '';
