-- New accounts per client address, for a cap on how many one address can
-- create in a day (SIGNUP_DAILY_LIMIT_PER_IP). One row per account created
-- while the cap is on, holding a keyed hash of the address (the /64 for
-- IPv6), never the address itself. Rows older than a day are deleted as new
-- ones are written; nothing ties a row to the account.
CREATE TABLE IF NOT EXISTS signup_addresses (
    address_hash TEXT        NOT NULL,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_signup_addresses_hash ON signup_addresses (address_hash, created_at);
CREATE INDEX IF NOT EXISTS idx_signup_addresses_created ON signup_addresses (created_at);
