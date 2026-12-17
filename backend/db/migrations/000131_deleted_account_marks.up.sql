-- What a deleted account leaves behind so that deleting it and signing up
-- again does not reset its AI credits or free its place under a sign-up cap:
-- keyed hashes of its sign-in identities (never the identities themselves),
-- what it had spent of the month's AI credits, and when and how it was let
-- in. A row is kept only until expires_at: the end of that month, or a week
-- after the admission if that is later.
CREATE TABLE IF NOT EXISTS deleted_account_marks (
    id              BIGSERIAL PRIMARY KEY,
    identity_hashes TEXT[] NOT NULL,
    spent_micros    BIGINT NOT NULL DEFAULT 0,
    spent_month     TIMESTAMPTZ NOT NULL,
    approved_at     TIMESTAMPTZ,
    signup_source   TEXT NOT NULL DEFAULT '',
    expires_at      TIMESTAMPTZ NOT NULL,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_deleted_account_marks_hashes ON deleted_account_marks USING GIN (identity_hashes);
CREATE INDEX IF NOT EXISTS idx_deleted_account_marks_expires ON deleted_account_marks (expires_at);
CREATE INDEX IF NOT EXISTS idx_deleted_account_marks_approved ON deleted_account_marks (approved_at) WHERE approved_at IS NOT NULL;

-- AI spend an account carried over from a deleted account of the same
-- person, counted against carried_ai_spend_month's allowance only.
ALTER TABLE users ADD COLUMN IF NOT EXISTS carried_ai_spend_micros BIGINT NOT NULL DEFAULT 0;
ALTER TABLE users ADD COLUMN IF NOT EXISTS carried_ai_spend_month TIMESTAMPTZ;
