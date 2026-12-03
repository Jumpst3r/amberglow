DROP INDEX IF EXISTS idx_documents_read_later;
ALTER TABLE documents
    DROP COLUMN IF EXISTS read_later,
    DROP COLUMN IF EXISTS read_later_added_at;
