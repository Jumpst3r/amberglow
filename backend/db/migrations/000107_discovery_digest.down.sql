DROP TABLE IF EXISTS discovery_digest_items;
ALTER TABLE users DROP COLUMN IF EXISTS timezone;
ALTER TABLE users DROP COLUMN IF EXISTS digest_sent_at;
ALTER TABLE users DROP COLUMN IF EXISTS digest_day;
ALTER TABLE users DROP COLUMN IF EXISTS discovery_digest;
