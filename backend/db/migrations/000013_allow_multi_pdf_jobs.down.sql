-- Restore the original index that covers all job types including pdf.
DROP INDEX IF EXISTS idx_jobs_one_running_per_user_type;
CREATE UNIQUE INDEX idx_jobs_one_running_per_user_type
    ON jobs (user_id, type) WHERE status = 'running';
