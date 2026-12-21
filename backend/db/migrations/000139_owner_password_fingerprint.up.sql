-- A salted fingerprint of the single-user password, so a restart with a new
-- AMBERGLOW_PASSWORD can tell the password changed and end what the old one
-- let in. NULL on every account but the single-user owner.
ALTER TABLE users ADD COLUMN IF NOT EXISTS password_fingerprint TEXT;
