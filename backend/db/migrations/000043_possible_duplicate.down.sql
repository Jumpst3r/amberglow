DROP INDEX IF EXISTS idx_documents_possible_duplicate_of;
ALTER TABLE documents DROP COLUMN IF EXISTS possible_duplicate_signal;
ALTER TABLE documents DROP COLUMN IF EXISTS possible_duplicate_of;
