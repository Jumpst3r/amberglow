DROP INDEX IF EXISTS idx_extension_tokens_expires_at;

ALTER TABLE extension_tokens
    DROP COLUMN IF EXISTS expires_at,
    DROP COLUMN IF EXISTS scopes,
    DROP COLUMN IF EXISTS token_version;
