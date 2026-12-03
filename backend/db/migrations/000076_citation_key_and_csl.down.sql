DROP INDEX IF EXISTS idx_documents_owner_citation_key;
ALTER TABLE documents DROP COLUMN IF EXISTS raw_csl;
ALTER TABLE documents DROP COLUMN IF EXISTS citation_key;
