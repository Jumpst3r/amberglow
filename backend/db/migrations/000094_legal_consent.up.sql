-- Acceptance of the Terms of Use and acknowledgement of the Privacy Policy.
--
-- Only accounts created from now on are asked: existing rows get
-- consent_required = FALSE and are never shown the consent screen; the column
-- then defaults to TRUE so every new account starts out owing it.
--
-- legal_acceptances keeps one row per document version an account agreed to
-- (db.TermsVersion, db.PrivacyVersion), so it shows which text was accepted
-- and when, and a later material change can ask those accounts again.
ALTER TABLE users ADD COLUMN IF NOT EXISTS consent_required BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE users ALTER COLUMN consent_required SET DEFAULT TRUE;

CREATE TABLE IF NOT EXISTS legal_acceptances (
    user_id     TEXT        NOT NULL,
    document    TEXT        NOT NULL CHECK (document IN ('terms', 'privacy')),
    version     TEXT        NOT NULL,
    accepted_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (user_id, document, version)
);
