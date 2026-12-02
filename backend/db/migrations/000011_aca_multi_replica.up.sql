-- OAuth state store: moves CSRF nonces from per-replica memory to Postgres
-- so login/callback can land on different ACA replicas.
CREATE TABLE IF NOT EXISTS oauth_states (
    nonce         TEXT PRIMARY KEY,
    redirect_path TEXT NOT NULL DEFAULT '',
    expires_at    TIMESTAMPTZ NOT NULL
);

-- Index for cleanup of expired entries.
CREATE INDEX IF NOT EXISTS idx_oauth_states_expires_at ON oauth_states (expires_at);

-- Prevent duplicate running jobs of the same type per user.
-- Two replicas racing to start a DBLP or citation-count job will conflict
-- on this index instead of both inserting.
CREATE UNIQUE INDEX IF NOT EXISTS idx_jobs_one_running_per_user_type
    ON jobs (user_id, type) WHERE status = 'running';

-- Cross-replica pause signalling for long-running jobs. The worker goroutine
-- checks this column instead of an in-memory flag, so a pause request from
-- any replica is visible to the replica actually running the job.
ALTER TABLE jobs ADD COLUMN IF NOT EXISTS pause_requested BOOLEAN NOT NULL DEFAULT FALSE;
