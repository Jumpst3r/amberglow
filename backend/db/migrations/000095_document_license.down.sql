DROP TRIGGER IF EXISTS documents_license_recheck ON documents;
DROP FUNCTION IF EXISTS documents_license_recheck();
DROP INDEX IF EXISTS idx_documents_license_unchecked;
ALTER TABLE documents DROP COLUMN IF EXISTS license_checked_at;
ALTER TABLE documents DROP COLUMN IF EXISTS license_source;
ALTER TABLE documents DROP COLUMN IF EXISTS license_url;
ALTER TABLE documents DROP COLUMN IF EXISTS license;
