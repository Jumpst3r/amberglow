-- A generic OpenID Connect provider (auth/oidc.go) signs people in on
-- multi-user installs, beside the hosted service's GitHub and Google.
ALTER TABLE user_identities DROP CONSTRAINT IF EXISTS user_identities_provider_check;
ALTER TABLE user_identities ADD CONSTRAINT user_identities_provider_check
    CHECK (provider IN ('github', 'google', 'oidc'));
