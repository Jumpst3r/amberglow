DROP INDEX IF EXISTS documents_work_inference_failed_idx;
ALTER TABLE documents DROP COLUMN IF EXISTS work_inferred_at;
ALTER TABLE documents DROP COLUMN IF EXISTS work_inference;
