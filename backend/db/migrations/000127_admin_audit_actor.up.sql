-- Which admin took each logged action. Empty for actions logged before this
-- column existed (the security-event copy of those names the admin).
ALTER TABLE admin_audit ADD COLUMN IF NOT EXISTS actor TEXT NOT NULL DEFAULT '';
