-- The partial unique index was too broad: it prevented multiple concurrent PDF
-- jobs per user, but PDF processing (via StartMulti) is designed to allow that.
-- Recreate the index excluding the 'pdf' type so only singleton job types
-- (dblp-refresh, citation-count) are constrained to one running per user.
DROP INDEX IF EXISTS idx_jobs_one_running_per_user_type;
CREATE UNIQUE INDEX idx_jobs_one_running_per_user_type
    ON jobs (user_id, type) WHERE status = 'running' AND type <> 'pdf';
