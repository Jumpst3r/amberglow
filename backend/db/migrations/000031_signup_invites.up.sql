-- Single-row table holding the current signup invite token. Scanning the
-- corresponding QR code skips the manual approval phase for new users.
CREATE TABLE IF NOT EXISTS signup_invites (
    id           INTEGER PRIMARY KEY DEFAULT 1,
    token        TEXT NOT NULL,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    created_by   TEXT,
    CONSTRAINT singleton CHECK (id = 1)
);

-- Carry an invite token through the OAuth round-trip so the callback can
-- verify it was the same one supplied at /auth/login.
ALTER TABLE oauth_states
    ADD COLUMN IF NOT EXISTS invite_token TEXT NOT NULL DEFAULT '';
