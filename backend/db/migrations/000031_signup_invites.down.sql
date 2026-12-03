ALTER TABLE oauth_states DROP COLUMN IF EXISTS invite_token;
DROP TABLE IF EXISTS signup_invites;
