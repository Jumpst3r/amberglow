-- Monotonic per-user token generation counter. It is embedded in every issued
-- JWT (the "tv" claim) and compared on validation, so bumping it invalidates
-- all of a user's outstanding tokens at once — the revocation lever the
-- otherwise-stateless (and long-lived, 7-day) MCP tokens lacked.
ALTER TABLE users ADD COLUMN IF NOT EXISTS token_version INTEGER NOT NULL DEFAULT 0;
