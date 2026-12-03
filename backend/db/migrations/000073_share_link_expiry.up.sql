-- Collection share links now expire.
--
-- expires_at holds the moment a link stops working. NULL means the link
-- never expires — an explicit opt-in the owner chooses when creating the
-- link. New links default to a 24-hour lifetime (set by the API layer).
--
-- This change applies retroactively: every existing link is stamped with an
-- expiry 24 hours after it was created, so links already older than a day
-- are treated as expired the moment this migration runs.
ALTER TABLE collection_share_links ADD COLUMN IF NOT EXISTS expires_at TIMESTAMPTZ;

UPDATE collection_share_links
SET expires_at = created_at + INTERVAL '24 hours'
WHERE expires_at IS NULL;
