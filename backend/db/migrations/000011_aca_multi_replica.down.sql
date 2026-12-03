DROP INDEX IF EXISTS idx_jobs_one_running_per_user_type;
DROP INDEX IF EXISTS idx_oauth_states_expires_at;
DROP TABLE IF EXISTS oauth_states;
ALTER TABLE jobs DROP COLUMN IF EXISTS pause_requested;
