DROP TABLE IF EXISTS pending_identity_links;

ALTER TABLE oauth_states
    DROP COLUMN IF EXISTS pending_link,
    DROP COLUMN IF EXISTS link_user_id,
    DROP COLUMN IF EXISTS pkce_verifier,
    DROP COLUMN IF EXISTS oidc_nonce,
    DROP COLUMN IF EXISTS provider;

-- users.email and users.avatar_url belong to 000084 and stay.
ALTER TABLE users
    DROP COLUMN IF EXISTS notify_email_opt_in,
    DROP COLUMN IF EXISTS email_source,
    DROP COLUMN IF EXISTS email_verified;

DROP TABLE IF EXISTS user_identities;
