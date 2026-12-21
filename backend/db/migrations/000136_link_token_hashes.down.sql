-- The code before 000136 looks links up by their plaintext token, which rows
-- created or sealed since no longer hold and which cannot be recovered in
-- SQL. Such links stop resolving after this down (they are not deleted): each
-- gets a unique placeholder that no link carries, so the column can be NOT
-- NULL again. Links that still had their plaintext keep working.
UPDATE collection_share_links SET token = 'unrecoverable:' || id::text WHERE token IS NULL;
UPDATE conversation_share_links SET token = 'unrecoverable:' || id::text WHERE token IS NULL;
UPDATE bib_feeds SET token = 'unrecoverable:' || id::text WHERE token IS NULL;
UPDATE invite_links SET token = 'unrecoverable:' || id::text WHERE token IS NULL;

ALTER TABLE collection_share_links ALTER COLUMN token SET NOT NULL;
ALTER TABLE conversation_share_links ALTER COLUMN token SET NOT NULL;
ALTER TABLE bib_feeds ALTER COLUMN token SET NOT NULL;
ALTER TABLE invite_links ALTER COLUMN token SET NOT NULL;

DROP INDEX IF EXISTS idx_collection_share_links_token_hash;
DROP INDEX IF EXISTS idx_conversation_share_links_token_hash;
DROP INDEX IF EXISTS idx_bib_feeds_token_hash;
DROP INDEX IF EXISTS idx_invite_links_token_hash;

ALTER TABLE invite_links DROP COLUMN IF EXISTS token_sealed;
ALTER TABLE invite_links DROP COLUMN IF EXISTS token_hash;
ALTER TABLE bib_feeds DROP COLUMN IF EXISTS token_sealed;
ALTER TABLE bib_feeds DROP COLUMN IF EXISTS token_hash;
ALTER TABLE conversation_share_links DROP COLUMN IF EXISTS token_sealed;
ALTER TABLE conversation_share_links DROP COLUMN IF EXISTS token_hash;
ALTER TABLE collection_share_links DROP COLUMN IF EXISTS token_hash;
