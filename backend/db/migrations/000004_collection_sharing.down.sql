DROP TABLE IF EXISTS collection_activity;
DROP TABLE IF EXISTS collection_members;
DROP TABLE IF EXISTS collection_share_links;

ALTER TABLE documents DROP COLUMN IF EXISTS collection_id;
DROP TABLE IF EXISTS collections;

ALTER TABLE highlights DROP COLUMN IF EXISTS user_name;
ALTER TABLE highlights DROP COLUMN IF EXISTS user_avatar;
