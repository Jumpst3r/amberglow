DROP INDEX IF EXISTS idx_documents_user_size;
ALTER TABLE pending_uploads DROP COLUMN IF EXISTS size_bytes;
ALTER TABLE documents DROP COLUMN IF EXISTS file_size_bytes;
