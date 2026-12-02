DROP INDEX IF EXISTS idx_documents_artifact_scan_pending;
ALTER TABLE documents DROP COLUMN IF EXISTS artifact_scanned_at;
DROP INDEX IF EXISTS idx_document_artifacts_document;
DROP INDEX IF EXISTS idx_document_artifacts_pending;
DROP TABLE IF EXISTS document_artifacts;
