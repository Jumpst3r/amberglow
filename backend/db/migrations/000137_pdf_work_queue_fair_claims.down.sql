DROP INDEX IF EXISTS idx_pdf_work_queue_claimed_by_user;
DROP INDEX IF EXISTS idx_pdf_work_queue_queued_by_user;
ALTER TABLE pdf_work_queue DROP COLUMN IF EXISTS user_id;
