-- Sign-in identities, kept apart from the account they sign in to.
--
-- Until now users.user_id was the GitHub login and sign-in looked the account
-- up by that login. A login can be renamed, and the freed name registered by
-- someone else, who then signed straight in to the original owner's library.
-- Sign-in now resolves (provider, subject), where subject is the provider's
-- immutable account id (GitHub's numeric id, Google's "sub"), and user_id is
-- just the account key everything else already hangs off. Existing accounts
-- keep their user_id unchanged, so no owned row anywhere has to move.
CREATE TABLE IF NOT EXISTS user_identities (
    provider       TEXT        NOT NULL CHECK (provider IN ('github', 'google')),
    subject        TEXT        NOT NULL,
    user_id        TEXT        NOT NULL REFERENCES users (user_id) ON DELETE CASCADE,
    -- Display handle at the provider: the GitHub login, the Google address.
    login          TEXT        NOT NULL DEFAULT '',
    email          TEXT        NOT NULL DEFAULT '',
    email_verified BOOLEAN     NOT NULL DEFAULT FALSE,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    last_login_at  TIMESTAMPTZ,
    PRIMARY KEY (provider, subject)
);

-- One identity per provider per account: linking a second Google account to
-- the same library is not a feature, and allowing it would make "disconnect
-- Google" ambiguous.
CREATE UNIQUE INDEX IF NOT EXISTS idx_user_identities_user_provider
    ON user_identities (user_id, provider);

CREATE INDEX IF NOT EXISTS idx_user_identities_verified_email
    ON user_identities (lower(email)) WHERE email_verified;

-- users.email (added by 000084 as the GitHub profile address) becomes the
-- address account notifications go to. It is chosen from the verified
-- addresses of the linked identities, and filled from the first one on
-- sign-in when empty. Notifications are opt-in.
ALTER TABLE users
    ADD COLUMN IF NOT EXISTS email_verified      BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN IF NOT EXISTS email_source        TEXT    NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS notify_email_opt_in BOOLEAN NOT NULL DEFAULT FALSE;

-- Addresses recorded so far came from the GitHub profile's public email,
-- which GitHub only lets a person set to one of their verified addresses.
UPDATE users
SET email = lower(trim(email)), email_verified = TRUE, email_source = 'github'
WHERE email <> '' AND email_source = '';

-- Per-flow data the callback needs: which provider the state belongs to, the
-- OIDC nonce and PKCE verifier, and the account a "connect another sign-in
-- method" flow links to (or the pending link a "you already have an account"
-- flow completes).
ALTER TABLE oauth_states
    ADD COLUMN IF NOT EXISTS provider      TEXT NOT NULL DEFAULT 'github',
    ADD COLUMN IF NOT EXISTS oidc_nonce    TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS pkce_verifier TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS link_user_id  TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS pending_link  TEXT NOT NULL DEFAULT '';

-- An identity that signed in with a verified address already belonging to
-- another account. It is not merged automatically: the person signs in to the
-- existing account with the method it already has, and the pending identity
-- is linked then. The token is only ever held in an HttpOnly cookie of the
-- browser that completed the first sign-in, so it cannot be handed to someone
-- else to link the identity into their account.
CREATE TABLE IF NOT EXISTS pending_identity_links (
    token          TEXT        PRIMARY KEY,
    provider       TEXT        NOT NULL,
    subject        TEXT        NOT NULL,
    login          TEXT        NOT NULL DEFAULT '',
    name           TEXT        NOT NULL DEFAULT '',
    avatar_url     TEXT        NOT NULL DEFAULT '',
    email          TEXT        NOT NULL,
    target_user_id TEXT        NOT NULL,
    expires_at     TIMESTAMPTZ NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_pending_identity_links_expires_at
    ON pending_identity_links (expires_at);
