-- Link tokens (collection and conversation share links, bibliography feeds,
-- signup invite links) were stored as issued, so reading these tables gave
-- every live link. Rows now keep the token's SHA-256 (token_hash), which
-- links are looked up by, and, where the app shows a link again, a copy
-- sealed with a key the database does not hold (token_sealed; see
-- db/link_tokens.go). token, the plaintext, becomes nullable: new rows leave
-- it empty, and the API clears it from existing rows at startup once it has
-- sealed them (db.SealLegacyLinkTokens).
--
-- The backfill hashes existing rows here so they resolve by hash at once.
-- These tables hold a few rows per account.
ALTER TABLE collection_share_links ADD COLUMN IF NOT EXISTS token_hash TEXT;
ALTER TABLE conversation_share_links ADD COLUMN IF NOT EXISTS token_hash TEXT;
ALTER TABLE conversation_share_links ADD COLUMN IF NOT EXISTS token_sealed TEXT;
ALTER TABLE bib_feeds ADD COLUMN IF NOT EXISTS token_hash TEXT;
ALTER TABLE bib_feeds ADD COLUMN IF NOT EXISTS token_sealed TEXT;
ALTER TABLE invite_links ADD COLUMN IF NOT EXISTS token_hash TEXT;
ALTER TABLE invite_links ADD COLUMN IF NOT EXISTS token_sealed TEXT;

UPDATE collection_share_links SET token_hash = encode(sha256(convert_to(token, 'UTF8')), 'hex')
WHERE token_hash IS NULL AND token IS NOT NULL;
UPDATE conversation_share_links SET token_hash = encode(sha256(convert_to(token, 'UTF8')), 'hex')
WHERE token_hash IS NULL AND token IS NOT NULL;
UPDATE bib_feeds SET token_hash = encode(sha256(convert_to(token, 'UTF8')), 'hex')
WHERE token_hash IS NULL AND token IS NOT NULL;
UPDATE invite_links SET token_hash = encode(sha256(convert_to(token, 'UTF8')), 'hex')
WHERE token_hash IS NULL AND token IS NOT NULL;

CREATE UNIQUE INDEX IF NOT EXISTS idx_collection_share_links_token_hash ON collection_share_links (token_hash);
CREATE UNIQUE INDEX IF NOT EXISTS idx_conversation_share_links_token_hash ON conversation_share_links (token_hash);
CREATE UNIQUE INDEX IF NOT EXISTS idx_bib_feeds_token_hash ON bib_feeds (token_hash);
CREATE UNIQUE INDEX IF NOT EXISTS idx_invite_links_token_hash ON invite_links (token_hash);

ALTER TABLE collection_share_links ALTER COLUMN token DROP NOT NULL;
ALTER TABLE conversation_share_links ALTER COLUMN token DROP NOT NULL;
ALTER TABLE bib_feeds ALTER COLUMN token DROP NOT NULL;
ALTER TABLE invite_links ALTER COLUMN token DROP NOT NULL;
