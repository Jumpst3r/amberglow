DROP INDEX IF EXISTS documents_import_state_idx;
ALTER TABLE documents DROP COLUMN IF EXISTS import_state;
