-- TR-002: extension tokens were non-expiring, unscoped, full-account bearer
-- credentials. Give them an expiry, an explicit scope set and a pin to the
-- user's token generation so "revoke all tokens" reaches them too.

ALTER TABLE extension_tokens
    ADD COLUMN IF NOT EXISTS expires_at    TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS scopes        TEXT    NOT NULL DEFAULT 'collections:read,collections:write,documents:import',
    ADD COLUMN IF NOT EXISTS token_version INTEGER NOT NULL DEFAULT 0;

-- Existing tokens were issued with no expiry at all. Rather than logging every
-- installed extension out at deploy time, give them the standard 90-day window
-- starting now; the owner sees the date in Settings and can re-issue.
UPDATE extension_tokens
SET expires_at = now() + interval '90 days'
WHERE expires_at IS NULL;

ALTER TABLE extension_tokens ALTER COLUMN expires_at SET NOT NULL;

-- Pin each existing token to its owner's current generation, so a later
-- "revoke all" invalidates it instead of leaving it a generation behind.
UPDATE extension_tokens t
SET token_version = u.token_version
FROM users u
WHERE u.user_id = t.user_id;

CREATE INDEX IF NOT EXISTS idx_extension_tokens_expires_at ON extension_tokens (expires_at);
